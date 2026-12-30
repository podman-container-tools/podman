#!/usr/bin/env python3

"""
Tests for docusaurus-markdown-export
"""

import json
import tempfile
import unittest
from importlib.machinery import SourceFileLoader
from importlib.util import module_from_spec, spec_from_loader
from pathlib import Path

spec = spec_from_loader(
    "dme", SourceFileLoader("dme", "hack/docusaurus-markdown-export")
)
dme = module_from_spec(spec)
spec.loader.exec_module(dme)


class TestLinkRewriting(unittest.TestCase):
    def test_rewrites_relative_man_links(self):
        known = {"podman", "podman-run", "podman-pull", "podmansh"}
        text = (
            "[podman(1)](podman.1.md), "
            "[podman-run(1)](./podman-run.1.md#options), "
            "[podmansh(1)](podmansh.1.md), "
            "[pull](podman-image-pull.1.md), "
            "[containers.conf(5)](containers.conf.5.md)"
        )
        out = dme.rewrite_links(text, known)
        self.assertIn("[podman(1)](/docs/commands/podman)", out)
        self.assertIn("[podman-run(1)](/docs/commands/podman-run#options)", out)
        self.assertIn("[podmansh(1)](/docs/commands/podmansh)", out)
        self.assertIn("[pull](/docs/commands/podman-pull)", out)
        self.assertIn(
            "[containers.conf(5)](https://github.com/containers/container-libs/blob/main/common/docs/containers.conf.5.md)",
            out,
        )

    def test_preserves_external_urls(self):
        known = {"podman-run"}
        url = "[upstream](https://github.com/containers/podman/blob/main/docs/source/markdown/podman-run.1.md)"
        self.assertEqual(dme.rewrite_links(url, known), url)


class TestMdxSanitization(unittest.TestCase):
    def test_escapes_placeholders_preserves_allowed_html_and_code(self):
        src = (
            "Use <container> or \\<image\\> with <code>flag</code> and `<raw>`.\n"
            "```bash\n"
            "podman run <image>\n"
            "```\n"
            "    indented <placeholder>\n"
        )
        out = dme.sanitize_for_mdx(src)
        self.assertIn("Use `<container>` or `<image>` with <code>flag</code> and `<raw>`.", out)
        self.assertIn("podman run <image>", out)
        self.assertIn("    indented <placeholder>", out)


class TestCommandTreeAndExport(unittest.TestCase):
    def _write_man(self, directory: Path, name: str, content: str) -> None:
        (directory / name).write_text(content, encoding="utf-8", newline="\n")

    def test_builds_tree_from_commands_rst_and_tables(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            md_dir = root / "markdown"
            out_dir = root / "out"
            md_dir.mkdir()

            (root / "Commands.rst").write_text(
                "Commands\n========\n\n"
                ":doc:`Podman <markdown/podman.1>` Global options\n\n"
                ":doc:`container <markdown/podman-container.1>` Manage containers\n\n"
                ":doc:`machine <markdown/podman-machine.1>` Manage VMs\n\n"
                ":doc:`quadlet <markdown/podman-quadlet.1>` Manage Quadlets\n",
                encoding="utf-8",
                newline="\n",
            )

            self._write_man(
                md_dir,
                "podman.1.md",
                "% podman 1\n\n## NAME\npodman - Simple management tool\n\n"
                "## COMMANDS\n| Command | Description |\n| --- | --- |\n"
                "| [podman-container(1)](podman-container.1.md) | Manage containers |\n",
            )
            self._write_man(
                md_dir,
                "podman-container.1.md",
                "% podman-container 1\n\n## NAME\npodman-container - Manage containers\n\n"
                "## COMMANDS\n| Command | Man Page | Description |\n| --- | --- | --- |\n"
                "| run | [podman-run(1)](podman-run.1.md) | Run a container |\n",
            )
            self._write_man(
                md_dir,
                "podman-run.1.md",
                "% podman-run 1\n\n## NAME\npodman-run - Run a command in a new container\n",
            )
            self._write_man(
                md_dir,
                "podman-machine.1.md",
                "% podman-machine 1\n\n## NAME\npodman-machine - Manage VMs\n\n"
                "## COMMANDS\n| Command | Man Page | Description |\n| --- | --- | --- |\n"
                "| os | [podman-machine-os(1)](podman-machine-os.1.md) | Manage OS |\n",
            )
            self._write_man(
                md_dir,
                "podman-machine-os.1.md",
                "% podman-machine-os 1\n\n## NAME\npodman-machine-os - Manage OS\n\n"
                "## COMMANDS\n| Command | Man Page | Description |\n| --- | --- | --- |\n"
                "| apply | [podman-machine-os-apply(1)](podman-machine-os-apply.1.md) | Apply OS |\n",
            )
            self._write_man(
                md_dir,
                "podman-machine-os-apply.1.md",
                "% podman-machine-os-apply 1\n\n## NAME\npodman-machine-os-apply - Apply OS\n",
            )
            self._write_man(
                md_dir,
                "podman-quadlet.1.md",
                "% podman-quadlet 1\n\n## NAME\npodman-quadlet - Manage Quadlets\n",
            )
            self._write_man(
                md_dir,
                "podman-systemd.unit.5.md",
                "% podman-systemd.unit 5\n\n# NAME\n\npodman\\-systemd.unit - Quadlet units\n",
            )
            self._write_man(
                md_dir,
                "podmansh.1.md",
                "% podmansh 1\n\n## NAME\npodmansh - Login shell\n",
            )

            count = dme.export_docs(md_dir, out_dir, "abc123", strict=True)
            self.assertEqual(count, 9)

            manifest = json.loads((out_dir / "manifest.json").read_text(encoding="utf-8"))
            self.assertEqual(manifest["revision"], "abc123")
            self.assertEqual(manifest["totalCount"], 9)

            top_slugs = [c["slug"] for c in manifest["commands"]]
            self.assertEqual(
                top_slugs,
                ["podman", "podman-container", "podman-machine", "podman-quadlet", "podmansh"],
            )

            by_slug = {c["slug"]: c for c in manifest["commands"]}
            self.assertEqual(by_slug["podman"]["subcommands"], [])
            self.assertEqual(
                [c["slug"] for c in by_slug["podman-container"]["subcommands"]],
                ["podman-run"],
            )
            machine_os = by_slug["podman-machine"]["subcommands"][0]
            self.assertEqual(machine_os["slug"], "podman-machine-os")
            self.assertEqual(
                [c["slug"] for c in machine_os["subcommands"]],
                ["podman-machine-os-apply"],
            )
            self.assertEqual(
                [c["slug"] for c in by_slug["podman-quadlet"]["subcommands"]],
                ["podman-systemd.unit"],
            )
            self.assertEqual(
                by_slug["podman-quadlet"]["subcommands"][0]["description"],
                "Quadlet units",
            )

    def test_strict_rejects_unexpanded_directives(self):
        with tempfile.TemporaryDirectory() as tmp:
            md_dir = Path(tmp) / "markdown"
            out_dir = Path(tmp) / "out"
            md_dir.mkdir()
            self._write_man(
                md_dir,
                "podman-run.1.md",
                "% podman-run 1\n\n## NAME\npodman-run - Run\n\n@@option detach\n",
            )
            with self.assertRaises(SystemExit):
                dme.export_docs(md_dir, out_dir, "test", strict=True)


if __name__ == "__main__":
    unittest.main()
