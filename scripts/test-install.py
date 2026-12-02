#!/usr/bin/env python3
"""Exercise the installer against real release archives over local HTTP."""

import functools
import hashlib
import http.server
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tempfile
import threading


class QuietHandler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *args):
        pass


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    root = Path(__file__).resolve().parents[1]
    distribution = Path(sys.argv[1]).resolve()
    architecture = "arm64" if platform.machine() == "arm64" else "amd64"
    archive_name = "am_darwin_{}.tar.gz".format(architecture)
    with tempfile.TemporaryDirectory(prefix="am-install-test-") as temporary:
        temporary = Path(temporary)
        assets = temporary / "assets"
        assets.mkdir()
        for filename in (archive_name, "checksums.txt"):
            shutil.copyfile(distribution / filename, assets / filename)
        handler = functools.partial(QuietHandler, directory=str(assets))
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            destination = temporary / "install prefix" / "bin"
            home = temporary / "home"
            home.mkdir()
            for filename in (".zshrc", ".bashrc"):
                (home / filename).write_text("# Existing shell configuration\n")
            environment = dict(os.environ, HOME=str(home))
            command = [
                "sh", str(root / "install.sh"),
                "--base-url", "http://127.0.0.1:{}".format(server.server_port),
                "--bin-dir", str(destination),
            ]

            def install(*arguments):
                return subprocess.run(
                    command + list(arguments), env=environment,
                    capture_output=True, text=True, check=False,
                )

            result = install()
            assert result.returncode == 0, result.stdout + result.stderr
            binary = destination / "am"
            summary = subprocess.check_output([str(binary), "--version"], text=True)
            assert summary.startswith("am version "), summary
            version = summary.split()[2]
            assert subprocess.check_output([str(binary), "version"], text=True) == summary
            expected_digest = digest(binary)
            result = install("--version", version)
            assert result.returncode == 0, result.stdout + result.stderr
            assert digest(binary) == expected_digest

            blocked_destination = temporary / "blocked"
            (blocked_destination / "am").mkdir(parents=True)
            result = install("--bin-dir", str(blocked_destination))
            assert result.returncode != 0 and "is a directory" in result.stderr
            assert list((blocked_destination / "am").iterdir()) == []

            result = install("--version", "99.88.77")
            assert result.returncode != 0 and "does not match" in result.stderr
            assert digest(binary) == expected_digest

            archive = assets / archive_name
            with archive.open("ab") as output:
                output.write(b"corrupted")
            result = install()
            assert result.returncode != 0 and "checksum mismatch" in result.stderr
            assert digest(binary) == expected_digest
            shutil.copyfile(distribution / archive_name, archive)

            checksums = assets / "checksums.txt"
            checksums.write_text("0" * 64 + "  unrelated.tar.gz\n")
            result = install()
            assert result.returncode != 0 and "missing or ambiguous" in result.stderr
            assert digest(binary) == expected_digest

            for filename in (".zshrc", ".bashrc"):
                assert (home / filename).read_text() == "# Existing shell configuration\n"
            assert not list(destination.glob(".am-install.*"))
            print("Installer checks passed: install, pinned reinstall, version mismatch,")
            print("directory collisions, corrupt archives, missing checksums, and unchanged shell files.")
        finally:
            server.shutdown()
            server.server_close()
            worker.join()


if __name__ == "__main__":
    main()
