# macOS releases

The first distribution round targets macOS ARM64 and AMD64. GoReleaser builds
both packages; the workflow tests each architecture on its matching macOS runner.
Linux and Windows packages are outside this release configuration.

## Local validation

Install Go as specified by `go.mod` and GoReleaser 2.20.3. From the repository root:

```sh
go test -count=1 ./...
goreleaser check
goreleaser release --snapshot --clean
python3 scripts/test-install.py dist
```

Snapshot builds do not publish anything. Their version and commit are recorded
in `dist/metadata.json` and in the executable's `--version` output. Source builds
without release flags identify themselves as `dev`.

The output contains:

- `am_darwin_arm64.tar.gz` and `am_darwin_amd64.tar.gz`;
- `checksums.txt` with the archive SHA-256 digests;
- release metadata for local inspection.

Each archive contains `am`, `README.md`, `LICENSE`, and the Bash/Zsh completion files. The
installer test serves the real package over loopback HTTP and checks successful
installation, a pinned reinstall, version mismatches, checksum failures, and
preservation of existing shell configuration. It uses a temporary installation
directory and does not replace the user's installed `am`.

GoReleaser's completion hook writes only into `build/completions`. Distribution
and build outputs are ignored by Git. Keep binaries and archives out of commits.

## Local Homebrew validation

The Homebrew manifest and update helper belong to
[`wizicer/homebrew-tap`](https://github.com/wizicer/homebrew-tap).
In a local checkout of that tap, run:

```sh
python3 -m unittest discover -s tests -v
python3 scripts/local_am_brew_test.py "$AM_ARTIFACT_DIR" --version "$AM_SNAPSHOT_VERSION"
```

Set `AM_ARTIFACT_DIR` to the absolute path of this project's `dist` directory and
`AM_SNAPSHOT_VERSION` to its metadata version. The helper renders a temporary
formula pointing to a loopback HTTP server, runs an actual Homebrew installation
and formula test, then uninstalls the test package and removes its temporary tap.
It refuses to replace an existing Homebrew `am` or an occupied Homebrew binary
path. The checked-in formula retains HTTPS release URLs.

Update the public tap manifest only from actual published release assets.
Local snapshots are used only by the isolated validation helper.

## Publish a version

1. Review the project's MIT license, public repository contents, and release version.
   Release archives must include the main project's `LICENSE` file.
2. Push the reviewed source changes and verify the ARM64 and Intel CI jobs.
3. Create and push a semantic version tag such as `v0.2.2`.
4. The release workflow waits for validation and publishes the GitHub Release
   using its repository-scoped token. Review the source and version before pushing
   the tag; no local GitHub CLI or personal API token is required. The release
   job cross-compiles both macOS packages on Linux after native macOS validation.
5. Download both archives and `checksums.txt` from that release. Use the actual
   release artifacts rather than a local snapshot when updating the tap:

   ```sh
   python3 scripts/update_am_formula.py --version 0.2.2 --artifact-dir "$AM_ARTIFACT_DIR"
   ```

6. Review, test, commit, and push the tap's release-manifest update. Verify a fresh
   `brew install wizicer/tap/am` and `brew test wizicer/tap/am`.

The GitHub Actions release job uses its repository-scoped `GITHUB_TOKEN`. This
round does not require a cross-repository token or automatically push changes to
the tap. The tap update is a separate reviewed change.

## Installation behavior

The standalone installer defaults to `wizicer/agents-management`, supports
`--version` and `--bin-dir`, and replaces only the executable after validating
the archive and running its version command. `--base-url` selects an alternate
asset directory for a mirror or a loopback test. It never uses `sudo` or edits
shell startup files.

Homebrew installs completions into its standard directories. Standalone users
can explicitly run `am install` for shell integration; that command updates shell
startup files. Runtime dependencies such as SSH, Git, rsync/tar, and SQLite remain
separate from the prebuilt `am` executable.
