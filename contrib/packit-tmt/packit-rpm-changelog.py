#!/usr/bin/env python3

# Bugzilla lookup is best-effort:
# - External API failures must never block downstream release proposals.
# - Each CVE is resolved independently; successful mappings are preserved.
# - Missing or ambiguous CVE-to-bug mappings are warnings.
# - Failed lookups are reported, and subsequent CVEs are still attempted.
# - If upstream release notes cannot be retrieved, fall back to a generic
#   changelog entry.
#
# The stdout of this script should be used during `propose_downstream` in the
# `changelog-entry` action as documented by packit here:
# https://packit.dev/docs/configuration/actions#syncing-the-release
#
# The `fixes rhbz#<id>` references in the generated RPM changelog are
# recognized by Bodhi and associate the Fedora package-tracking bugs with
# the corresponding updates. With Bodhi's `close_bugs` option enabled (the
# default), Bodhi updates the associated bugs as the update moves through
# testing and stable, and closes the tracking bug when the update reaches
# stable.
#
# Currently we can only track `[fedora-all]` bugs; it would be incorrect to
# close a branch-dependent bug from another branch. Unfortunately, packit
# doesn't pass any dist-git or branch information to the script and so it's
# impossible to create branch-specific changelogs.
#
# The first associated update to reach stable closes the bug. Bodhi does not
# wait for fixes in every affected branch. Subsequent branch updates can still
# be recorded against the already-closed bug, as demonstrated by:
# - https://bugzilla.redhat.com/show_bug.cgi?id=2509382
# - https://bugzilla.redhat.com/show_bug.cgi?id=2509384
# - https://bugzilla.redhat.com/show_bug.cgi?id=1881345

# TODO: Remove all GitHub-related code once upstream merges
# https://github.com/packit/packit/pull/2800.

import argparse
import json
import re
import sys
import time
from collections.abc import Callable
from datetime import datetime, timezone
from email.utils import parsedate_to_datetime
from os import getenv
from math import isfinite
from urllib.error import HTTPError
from urllib.parse import urlencode, urlparse
from urllib.request import Request, urlopen


# The user agent to use for all requests.
# TODO: Include a mail here?
USER_AGENT = "rh-container-tools-changelog-generator/1.0"

# How long to wait for an individual HTTP operation (in seconds).
HTTP_TIMEOUT = 20

# Maximum total time spent on release-note and Bugzilla lookups, including
# retries and backoff delays. This can be overridden with --timeout-minutes.
DEFAULT_TIMEOUT_MINUTES = 5.0

# The Red Hat bugzilla endpoint.
BUGZILLA_URL = "https://bugzilla.redhat.com"

# The GitHub API endpoint.
GITHUB_API = "https://api.github.com"


class BugzillaLookupError(Exception):
    """A Bugzilla issue could not be reliably associated with a CVE."""


class TimeoutPoolExhausted(TimeoutError):
    """The script's global time budget has been exhausted."""

class TimeoutPool:
    """A shared wall-clock budget for network requests and retry waits.

    Request timeouts are capped by the remaining budget, and retry waits
    are rejected if they would exhaust it. This is a best-effort budget,
    not a strict deadline for the entire script: individual blocking
    socket operations can cause a request to run past the deadline.
    """
    def __init__(self, timeout_seconds: float):
        if not isfinite(timeout_seconds) or timeout_seconds <= 0:
            raise ValueError("timeout_seconds must be a finite positive number")

        self.timeout_seconds = timeout_seconds
        self.deadline = time.monotonic() + timeout_seconds

    def remaining(self) -> float:
        """Return the remaining time or raise `TimeoutPoolExhausted`."""
        remaining = self.deadline - time.monotonic()
        if remaining <= 0:
            raise TimeoutPoolExhausted(
                "Global timeout budget of "
                f"{self.timeout_seconds / 60:g} minutes exhausted."
            )
        return remaining

    def request_timeout(self, maximum: float) -> float:
        """Return a per-request timeout bounded by the remaining budget."""
        return min(maximum, self.remaining())

    def sleep(self, seconds: float) -> None:
        """Sleep for the requested duration without exceeding the budget."""
        remaining = self.remaining()
        if seconds >= remaining:
            raise TimeoutPoolExhausted(
                "Global timeout budget would be exhausted by sleep"
                f"({seconds:.1f}s requested, {remaining:.1f}s remaining)."
            )

        time.sleep(seconds)
        self.remaining()


def eprint(*args, **kwargs):
    """Wrapper around `print()` that outputs to stderr."""
    print(*args, file=sys.stderr, **kwargs)


RetryCallback = Callable[[Exception, int], float | None]


def _retry_after_seconds(headers) -> float | None:
    """Parse an HTTP Retry-After header as seconds or an HTTP date."""
    value = headers.get("Retry-After")
    if not value:
        return None

    try:
        return max(0.0, float(value))
    except (TypeError, ValueError):
        try:
            retry_at = parsedate_to_datetime(value)
            if retry_at.tzinfo is None:
                retry_at = retry_at.replace(tzinfo=timezone.utc)
            return max(
                0.0,
                (retry_at - datetime.now(timezone.utc)).total_seconds(),
            )
        except (TypeError, ValueError, OverflowError):
            return None


def _backoff(attempt: int, initial_secs: float = 1.0) -> float:
    """Return exponentially increasing backoff."""
    if attempt < 1:
        raise ValueError("attempt must be >= 1")

    return initial_secs * 2 ** (attempt - 1)


def default_retry_callback(error: Exception, attempt: int) -> float | None:
    """Generic retry policy for transient HTTP and transport failures.

    Return the delay before retrying, or `None` to propagate the error.
    `attempt` is the 1-based number of the request that just failed.
    """
    if isinstance(error, HTTPError):
        if error.code not in {408, 429, 500, 502, 503, 504}:
            return None

        retry_after = _retry_after_seconds(error.headers)
        return retry_after if retry_after is not None else _backoff(attempt)

    # urllib wraps many transport failures (DNS, TLS, socket errors) in
    # OSError-derived exceptions.
    if isinstance(error, OSError):
        return _backoff(attempt)

    return None


def github_retry_callback(error: Exception, attempt: int) -> float | None:
    """Generic HTTP retries plus GitHub-specific 403/429 rate-limit handling."""
    if not isinstance(error, HTTPError) or error.code not in (403, 429):
        return default_retry_callback(error, attempt)

    headers = error.headers
    error_body = error.read().decode("utf-8", errors="replace").casefold()
    retry_after = _retry_after_seconds(headers)
    primary_limit_exhausted = headers.get("X-RateLimit-Remaining") == "0"
    rate_limit_message = "rate limit" in error_body

    # A GitHub 403/429 is not automatically a rate limit, so retry only when the
    # response says so.
    if not (
        retry_after is not None
        or primary_limit_exhausted
        or rate_limit_message
    ):
        return None

    if retry_after is not None:
        return retry_after

    if primary_limit_exhausted:
        reset_at = headers.get("X-RateLimit-Reset")
        if reset_at:
            try:
                return max(0.0, float(reset_at) - time.time())
            except (TypeError, ValueError):
                pass

    # GitHub recommends waiting at least one minute for secondary rate limits
    # when no more specific retry time is supplied.
    return _backoff(attempt, initial_secs=60.0)


def fetch(
    url: str,
    extra_headers: dict[str, str],
    timeout: int = HTTP_TIMEOUT,
    retries: int = 3,
    retry_callback: RetryCallback = default_retry_callback,
    *,
    timeout_pool: TimeoutPool,
) -> str:
    """Fetch a URL, delegating all retry decisions to `retry_callback`.

    The callback receives the exception and the 1-based failed-attempt number.
    It returns a delay in seconds to retry, or `None` to propagate the error.
    `retries` is the number of retries after the initial request.
    """
    headers = {"User-Agent": USER_AGENT}
    headers.update(extra_headers)
    request = Request(url, headers=headers)
    retries = max(retries, 0)

    for attempt in range(1, retries + 2):
        try:
            request_timeout = timeout_pool.request_timeout(timeout)
            with urlopen(request, timeout=request_timeout) as response:
                result = response.read().decode("utf-8")
            timeout_pool.remaining()
            return result
        except TimeoutPoolExhausted:
            raise
        except Exception as error:
            # Fail on exhausted retries.
            if attempt > retries:
                raise

            # Fail if we weren't provided a delay to retry with.
            delay = retry_callback(error, attempt)
            if delay is None:
                raise

            # A delay was provided, make sure we don't exhaust our timeout pool.
            delay = max(0.0, float(delay))
            remaining = timeout_pool.remaining()
            if delay >= remaining:
                raise TimeoutPoolExhausted(
                    "Global timeout budget would be exhausted by retry delay "
                    f"({delay:.1f}s requested, {remaining:.1f}s remaining)."
                ) from error

            # Warn and retry!
            host = urlparse(url).hostname or "remote host"
            eprint(
                f"WARNING: Request to {host} failed ({error}); "
                f"retrying in {delay:.1f}s (retry {attempt}/{retries})."
            )
            timeout_pool.sleep(delay)

    raise RuntimeError(f"Request to {url} failed after {retries + 1} attempts")


# Matches the specific `* Addresses CVE-XXXX-XXXXX` line
ADDRESSED_CVE_RE = re.compile(r"^\s*[-*]\s+Addresses\s+\[?(CVE-\d{4}-\d+)\b")

def extract_cves(release_notes: str) -> list[str]:
    """Extracts addressed CVEs from anywhere in the `release_notes`."""
    cves = (
        match.group(1)
        for line in release_notes.splitlines()
        if (match := ADDRESSED_CVE_RE.match(line))
    )

    return list(dict.fromkeys(cves))


def fetch_release_notes(
    git_org: str,
    git_repo: str,
    tag: str,
    *,
    timeout_pool: TimeoutPool
) -> str:
    """Fetch the release notes for `git_org/git_repo:tag` from GitHub."""
    url = f"{GITHUB_API}/repos/{git_org}/{git_repo}/releases/tags/{tag}"
    headers = { "Accept": "application/vnd.github+json" }
    data = fetch(
        url,
        headers,
        retry_callback=github_retry_callback,
        timeout_pool=timeout_pool,
    )
    release_data = json.loads(data)
    return release_data.get("body") or ""


def get_bugzilla_issues(
    cve: str,
    component: str,
    product: str = "Fedora",
    *,
    timeout_pool: TimeoutPool,
) -> list[int]:
    """Find the unique Fedora tracking bug for a full CVE identifier `cve` for
    `component` (such as podman, buildah, containers-common).

    Returns the ID of the package-specific Fedora tracking issue.
    """
    if not re.fullmatch(r"CVE-\d{4}-\d+", cve):
        raise ValueError(f"Invalid CVE identifier: {cve}")

    # Search by summary rather than by CVE alias. Tracking bugs
    # generally have the CVE in their summary but don't have an alias.
    #
    # Most results will have 1 bug for this specific cve/component/product
    # filter, sometimes more if there are duplicated or branch-specific bugs,
    # so the limit of 100 is _extremely_ unlikely to ever be hit with this
    # search, it's here as a catch-all thing. This is the reason why we don't
    # implement paging here.
    params = {
        "product": product,
        "component": component,
        "short_desc_type": "substring",
        "short_desc": cve,
        "include_fields": (
            "id,summary,product,component,status,resolution"
        ),
        "limit": 100,
    }

    url = f"{BUGZILLA_URL}/rest/bug?{urlencode(params)}"
    headers = { "Accept": "application/json" }
    data = json.loads(fetch(url, headers, timeout_pool=timeout_pool))
    bugs = data.get("bugs")

    if not isinstance(bugs, list):
        raise RuntimeError("Unexpected response from Bugzilla API")

    # Verify the search results rather than blindly trusting the API.
    cve_pattern = re.compile(rf"\b{re.escape(cve)}\b", re.IGNORECASE)

    def normalize_field(value) -> set[str]:
        """Normalize a Bugzilla field to a set of case-insensitive strings."""
        if isinstance(value, str):
            return {value.casefold()}

        if isinstance(value, (list, tuple, set)):
            return {
                item.casefold()
                for item in value
                if isinstance(item, str)
            }

        return set()

    # Match the requested product/component and the complete CVE.
    component_matches = [
        bug for bug in bugs
        if product.casefold() in normalize_field(bug.get("product"))
        and component.casefold() in normalize_field(bug.get("component"))
        and isinstance(bug.get("summary"), str)
        and cve_pattern.search(bug["summary"])
    ]

    # Only [fedora-all] trackers are safe: this changelog may be used for
    # updates to multiple Fedora branches, and a branch-specific tracker could
    # be closed by an update for the wrong branch.
    fedora_all_pattern = re.compile(r"\[fedora-all\]", re.IGNORECASE)
    matches = [
        bug for bug in component_matches
        if fedora_all_pattern.search(bug.get("summary", ""))
    ]

    if not matches and component_matches:
        details = ", ".join(
            f"#{bug.get('id')}: {bug.get('summary')}"
            for bug in component_matches
        )
        raise BugzillaLookupError(
            f"Found no [fedora-all] {product}/{component} tracking bug for "
            f"{cve}; only branch-specific tracking bugs were found: {details}"
        )

    if not matches:
        raise BugzillaLookupError(
            f"No [fedora-all] {product}/{component} tracking bug found for "
            f"{cve}."
        )

    # Multiple trackers are ambiguous, so don't guess.
    if len(matches) > 1:
        details = ", ".join(
            f"#{bug.get('id')}: {bug.get('summary')}"
            for bug in matches
        )
        raise BugzillaLookupError(
            f"Multiple {component} tracking bugs found for {cve}: {details}"
        )

    # Exactly one suitable tracker was found.
    tracker = matches[0]
    tracker_id = int(tracker["id"])

    # If closed, a tracker may still be relevant to later branch updates, so
    # include it as long as the CVE/package match is unique.
    if (
        tracker.get("resolution")
        or str(tracker.get("status", "")).upper() == "CLOSED"
    ):
        eprint(
            f"INFO: {product}/{component} tracking bug #{tracker_id} for {cve} "
            "is already closed; including it in the changelog anyway."
        )

    return [tracker_id]


def parse_env_and_args() -> argparse.Namespace:
    """Parses and validates the required env vars and program arguments."""
    # We require some Packit set env vars. Format of the dictionary here is:
    # { ENV_VAR: (argparse_namespace_variable, description) }
    required_env = {
        "PACKIT_PROJECT_VERSION": (
            "upstream_version",
            "Version that will be set in the RPM spec file.",
        ),
        "PACKIT_PROJECT_UPSTREAM_TAG": (
            "upstream_tag",
            "Upstream Git tag corresponding to the release.",
        ),
    }

    env_info = "Required environment variables (provided by Packit in the" + \
        " `changelog-entry` command of `propose-downstream`):\n"
    env_info += "\n".join(
        f"    {name}\n        {description}"
        for name, (_, description) in required_env.items()
    )

    description = "Generate RPM changelog entries from upstream release notes."

    # Parse the arguments passed to the program.
    parser = argparse.ArgumentParser(
        description=description,
        epilog=env_info,
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )

    parser.add_argument("--git-org", required=True,
        help="Upstream Git organization (e.g. podman-container-tools).")
    parser.add_argument("--git-repo", required=True,
        help="Upstream Git repository (e.g. podman).")
    parser.add_argument("--bugzilla-component",
        help="Bugzilla component to search for tracking bugs "
             "(default: same as git-repo).")
    parser.add_argument("--bugzilla-product", default="Fedora",
        help="Bugzilla product to search for tracking bugs "
             "(default: Fedora).")

    timeout_minutes_str = "--timeout-minutes"
    parser.add_argument(timeout_minutes_str, type=float,
        default=DEFAULT_TIMEOUT_MINUTES,
        help="Maximum total wall-clock time for all GitHub and Bugzilla "
             "requests combined, including retries and backoff delays "
             "(default: %(default)s minutes).")

    args = parser.parse_args()

    # Validate our timeout pool.
    if not isfinite(args.timeout_minutes) or args.timeout_minutes <= 0:
        parser.error(f"{timeout_minutes_str} must be a finite positive number")

    # By default, the bugzilla component is the same as the repo.
    if args.bugzilla_component is None:
        args.bugzilla_component = args.git_repo

    # Error out on missing env vars.
    missing = [name for name in required_env if not getenv(name)]

    if missing:
        parser.error(
            "Missing required environment variables:\n"
            + "\n".join(f"  - {name}" for name in missing)
        )

    # Parse the env vars and save them to the parser namespace.
    for env_var, (attr, _) in required_env.items():
        setattr(args, attr, getenv(env_var))

    return args


def generate_changelog_lines(
    cves: list[str],
    bz_component: str,
    bz_product: str,
    *,
    timeout_pool: TimeoutPool,
) -> tuple[list[str], list[tuple[str, Exception]]]:
    """Fetches the issues for each CVE and generates a changelog line for each.

    Returns (changelog_lines, (cve, BugzillaLookupError))
    """
    # Fetch the issues for each CVE and generate a changelog line for them.
    changelog_lines = []
    warnings = []
    for idx, cve in enumerate(cves):
        try:
            bug_ids = get_bugzilla_issues(
                cve, bz_component, bz_product, timeout_pool=timeout_pool)
        except TimeoutPoolExhausted as e:
            # Preserve all CVEs, but do not start more lookups after the shared
            # time budget has been exhausted.
            warnings.extend((remaining_cve, e) for remaining_cve in cves[idx:])
            changelog_lines.extend(cves[idx:])
            break
        except Exception as e:
            # Intentionally catch all exceptions; each CVE lookup is
            # independent, and a failure should not discard successfully
            # resolved CVEs or prevent subsequent lookups.
            warnings.append((cve, e))
            changelog_lines.append(cve)
            continue

        fixes = ", ".join(f"fixes rhbz#{bug_id}" for bug_id in bug_ids)
        changelog_lines.append(f"{cve}: {fixes}")
    return (changelog_lines, warnings)


def print_changelog(
    upstream_version: str,
    changelog_lines: list[str],
    warnings: list[tuple[str, Exception]],
):
    """Prints out the final output of the script; changelog to stdout, warnings
    to stderr.
    """
    if warnings:
        eprint("\nWARNING: Some CVEs could not be automatically associated "
               "with Fedora Bugzilla issues.")
        eprint("The downstream update will proceed without the corresponding "
              "Bugzilla references.")
        eprint("Please inspect the following CVEs manually:")

        for cve, warning in warnings:
            eprint(f"  - {cve}: {str(warning)}")

    eprint("Generated RPM changelog:")
    print(f"- Update to {upstream_version} upstream release")
    for line in changelog_lines:
        print(f"- Addresses {line}")


def main():
    args = parse_env_and_args()
    timeout_pool = TimeoutPool(args.timeout_minutes * 60)

    # We must not block the update.
    try:
        release_notes = fetch_release_notes(
            args.git_org,
            args.git_repo,
            args.upstream_tag,
            timeout_pool=timeout_pool,
        )

        changelog_lines, warnings = generate_changelog_lines(
            extract_cves(release_notes),
            args.bugzilla_component,
            args.bugzilla_product,
            timeout_pool=timeout_pool,
        )

        print_changelog(args.upstream_version, changelog_lines, warnings)

    except Exception as e:
        eprint(f"FAILED to generate changelog: {e}")
        eprint("Falling back to single 'Updated to version' line.")
        print_changelog(args.upstream_version, [], [])


if __name__ == "__main__":
    main()
