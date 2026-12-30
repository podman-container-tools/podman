#!/usr/bin/env python3
"""
Script to regenerate Podman release notes from GitHub releases.

Set the GITHUB_TOKEN environment variable to authenticate requests against
the GitHub API. This raises the rate limit substantially, which matters when
running in CI.
"""

import sys
import os
import time
import re
import json
import datetime
import urllib.request
import urllib.error

# Configuration
OWNER = "podman-container-tools"
REPO = "podman"
MIN_VERSION = "v0.8.4"
OUTPUT_FILE = "RELEASE_NOTES.md"
API_BASE = "https://api.github.com/repos"

# Optional GitHub API token, read from the GITHUB_TOKEN environment
# variable. When set (e.g. in a CI job), requests are authenticated and
# subject to the much higher authenticated rate limit; when unset, they
# are made anonymously.
GITHUB_TOKEN = os.environ.get("GITHUB_TOKEN")

# Historical GitHub locations for this project. It was originally hosted at
# containers/libpod, moved to containers/podman, and now lives at OWNER/REPO.
# Links left over from older releases still point at the old paths, so rewrite
# them to the current location when compiling the notes.
#
# Only full https:// URLs are rewritten. Bare "github.com/containers/podman"
# strings are often Go import paths (e.g. in code samples or changelog notes
# about the import path itself), which must not be touched.
URL_MIGRATIONS = [
    (r"https://github\.com/containers/libpod(?![\w-])", f"https://github.com/{OWNER}/{REPO}"),
    (r"https://github\.com/containers/podman(?![\w-])", f"https://github.com/{OWNER}/{REPO}"),
]

# Ranked pre-release identifiers, ordered as PEP 440 does (a < beta < rc <
# pre < final release). Only used for sorting; pre-releases are filtered out of
# the generated notes regardless, so this just keeps the ordering sensible.
_PRE_RELEASE_ORDER = {
    "a": 0, "alpha": 0,
    "b": 1, "beta": 1,
    "c": 2, "rc": 2,
    "pre": 3, "preview": 3,
}

def parse_version(version):
    """
    Parse a version string into a tuple that orders the same way as
    packaging.version for the tags Podman publishes.

    Released tags are dotted numbers such as "4.9.0"; pre-releases append a
    suffix such as "-rc1". Implemented with the standard library only so the
    script needs no third-party packages. Every element of the returned tuple
    is an int, so the keys are always mutually comparable.
    """
    version = version.lstrip('v')

    # Split the numeric release portion from any pre/post-release suffix.
    match = re.match(r"([0-9]+(?:\.[0-9]+)*)", version)
    release_part = match.group(1) if match else version
    suffix = version[len(release_part):]

    release = [int(chunk) for chunk in release_part.split('.')]
    # Drop trailing zeros so "8.9", "8.9.0" and "8.9.0.0" compare equal,
    # matching packaging's zero-padding comparison.
    while release and release[-1] == 0:
        release.pop()

    if not suffix:
        # A bare release outranks any of its pre-releases.
        return (tuple(release), (1,))

    # Detect a pre-release keyword (e.g. rc, alpha, beta) and its number.
    pre = re.match(r"[-_.]*(alpha|a|beta|b|rc|c|pre|preview)[_.]*(\d*)",
                   suffix, re.IGNORECASE)
    if not pre:
        return (tuple(release), (1,))

    keyword = pre.group(1).lower()
    number = int(pre.group(2)) if pre.group(2) else 0
    return (tuple(release), (0, _PRE_RELEASE_ORDER.get(keyword, 2), number))

def compare_versions(v1, v2):
    """Compare two version strings, handling the 'v' prefix."""
    return parse_version(v1) >= parse_version(v2)

def has_hyphen(tag):
    """Check if a tag contains a hyphen (excluding the 'v' prefix)."""
    tag_clean = tag.lstrip('v')
    return '-' in tag_clean

def normalize_headers(body):
    """
    Normalize markdown headers in release body.
    Converts any ## headings to ### headings.
    """
    lines = body.split('\n')
    normalized_lines = []

    for line in lines:
        if re.match(r'^##(?!\s*#)', line):
            line = '###' + line[2:]
        normalized_lines.append(line)

    return '\n'.join(normalized_lines)

def rewrite_urls(text):
    """Rewrite historical GitHub URLs to the current repository location."""
    for pattern, replacement in URL_MIGRATIONS:
        text = re.sub(pattern, replacement, text, flags=re.IGNORECASE)
    return text

def check_rate_limit(headers):
    """
    Check GitHub API rate limit headers and return wait time in seconds.
    """
    retry_after = headers.get('Retry-After')
    if retry_after:
        return max(1, int(retry_after))

    remaining = headers.get('X-RateLimit-Remaining')
    if remaining and int(remaining) <= 5:
        reset = headers.get('X-RateLimit-Reset')
        if reset:
            # The reset timestamp is seconds since the Unix epoch. Pin it to
            # UTC so it is directly comparable with the aware UTC 'now' below.
            reset_time = datetime.datetime.fromtimestamp(int(reset), datetime.timezone.utc)
            now = datetime.datetime.now(datetime.timezone.utc)
            wait_seconds = (reset_time - now).total_seconds()
            return max(1, int(wait_seconds) + 1)

    return 0

def fetch_releases_page(page_num, per_page=100):
    """Fetch a page of releases from GitHub API."""
    url = f"{API_BASE}/{OWNER}/{REPO}/releases?per_page={per_page}&page={page_num}"

    req = urllib.request.Request(url)
    req.add_header('Accept', 'application/vnd.github.v3+json')
    req.add_header('User-Agent', 'Podman-Release-Notes-Generator')
    if GITHUB_TOKEN:
        req.add_header('Authorization', f'Bearer {GITHUB_TOKEN}')

    try:
        with urllib.request.urlopen(req) as response:
            headers = response.headers
            data = json.loads(response.read().decode('utf-8'))

            wait_time = check_rate_limit(headers)
            if wait_time > 0:
                print(f"Rate limit approaching, waiting {wait_time} seconds...")
                time.sleep(wait_time)

            return data
    except urllib.error.HTTPError as e:
        if e.code == 429:
            retry_after = e.headers.get('Retry-After', '60')
            wait_time = max(1, int(retry_after))
            print(f"Rate limited! Waiting {wait_time} seconds...")
            time.sleep(wait_time)
            return []
        elif e.code == 403:
            print(f"Error: Forbidden. Check your access to the repository.")
            sys.exit(1)
        else:
            print(f"HTTP Error {e.code}: {e.reason}")
            sys.exit(1)
    except Exception as e:
        print(f"Error fetching releases: {e}")
        sys.exit(1)

def fetch_all_releases():
    """Fetch all releases from GitHub API, handling pagination."""
    all_releases = []
    page = 1

    while True:
        print(f"Fetching page {page}...")
        releases = fetch_releases_page(page)

        if not releases:
            break

        all_releases.extend(releases)

        if len(releases) < 100:
            break

        page += 1
        time.sleep(1)

    return all_releases

def generate_release_notes(releases):
    """Generate release notes markdown from filtered releases."""
    lines = ["# Release Notes", ""]

    for release in releases:
        tag_name = release['tag_name']
        body = release['body']

        if has_hyphen(tag_name):
            continue

        if not compare_versions(tag_name, MIN_VERSION):
            continue

        version_header = tag_name.lstrip('v')
        lines.append(f"## {version_header}")

        normalized_body = rewrite_urls(normalize_headers(body)).replace('\r\n', '\n').replace('\n\n\n', '\n\n').lstrip('\n').rstrip('\n')
        lines.append(normalized_body)
        lines.append("")

    return '\n'.join(lines)

def main():
    if os.path.exists(OUTPUT_FILE):
        print(f"Error: {OUTPUT_FILE} already exists. Exiting without modifying.")
        sys.exit(1)

    if GITHUB_TOKEN:
        print("GITHUB_TOKEN is set; using authenticated API requests.")
    print(f"Fetching releases from {OWNER}/{REPO}...")
    releases = fetch_all_releases()
    print(f"Fetched {len(releases)} total releases.")

    # Sort releases by tag name in descending order (newest first)
    def get_version_key(release):
        return parse_version(release['tag_name'])

    releases.sort(key=get_version_key, reverse=True)

    print("Generating release notes...")
    release_notes = generate_release_notes(releases)

    with open(OUTPUT_FILE, 'w', encoding='utf-8') as f:
        f.write(release_notes)

    print(f"Successfully generated {OUTPUT_FILE}")

if __name__ == "__main__":
    main()
