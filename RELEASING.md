# Releasing Lys

Lys 2 is released by hand from the `lys-v2` branch, on a Mac with Apple
silicon. The GitHub workflows inherited from Kero (`release.yml`,
`publish-release.yml`) are not used: this repository has none of the
secrets they need.

Two rules come before every step below:

- A Fable review of the changes comes before every release.
- The owner approves every push and every release.

## MyGo fork

Lys builds against a fork of MyGo with a patch to its terminal
(`ScreenPaths`, for image thumbnails): `go.mod` replaces
`github.com/egoist/mygo` with `github.com/benjaminv/mygo`, branch `lys`.
To move to a newer MyGo, rebase `lys` onto it in a new branch, never by
rewriting `lys`: a released `go.mod` names its commit. Tag each commit
`go.mod` names (`lys-<version>`, with `-2` and on for more in one version), push the branch and tag, then
`go mod edit -replace github.com/egoist/mygo=github.com/benjaminv/mygo@<commit>`
and `go mod tidy`. Drop the replace once upstream has the patch.

## Steps

1. Pick the version: a patch (2.0.4 → 2.0.5) for fixes and small
   changes, a minor for features.

2. Add a `## <version>` section to the top of `CHANGELOG.md`, and set
   the version in `mygo.json` (`"version"`). `mygo build` refuses to sign
   an update without the changelog section, and its text shows in the
   app's update dialog. Write it for the people who use Lys, as
   [CLAUDE.md](CLAUDE.md) says: the final user-visible outcome only. Name
   settings as the app shows them (Settings › Hosts).

3. Commit the version and changelog, and check the tree is clean
   (`git status --short` prints nothing). Build only from that commit,
   so that the release's tag names the source of what ships.

4. Test, and stop on any failure:

   ```sh
   TMPDIR=/private/tmp/lt go test -timeout 500s ./...
   GOOS=linux go vet ./... && GOOS=windows go vet ./...
   sh -n scripts/install-server.sh
   ```

   `TestNewSaysAGoneWorkingDirectory` in `internal/cli` is a known
   failure inherited from Kero. The tmux tests run on a private tmux
   server and skip without tmux.

5. Export the update signing key, without printing it:

   ```sh
   export MYGO_UPDATER_PRIVATE_KEY="$(cat ~/.config/lys-release/mygo-update.key)"
   ```

6. Build and sign the server build, for every platform:

   ```sh
   rm -rf build/server && sh scripts/build-server.sh
   go run ./internal/update/sign build/server/lys-server-<version>-*
   ```

   The second command writes a `.sig` and a `.sha256` beside each
   archive.

7. Build the app, check its signature, launch it once, and pack it:

   ```sh
   go tool mygo build -platform darwin/arm64 -skip-dmg -skip-notarize -o <dir>
   cd <dir>
   codesign -v Lys.app
   COPYFILE_DISABLE=1 tar -czf Lys-darwin-arm64.app.tar.gz Lys.app
   ```

   Launch the built app with its own `LYS_HOME`, `LYS_SOCKET` and
   `LYS_CONFIG` in a scratch folder, so that it never touches the Lys
   you use.

8. Once approved, switch `gh` to the `benjaminv` account, push `lys-v2`,
   and check that its head is the commit you built:

   ```sh
   gh auth switch --user benjaminv
   git push origin lys-v2
   ```

9. Write the release notes (see below) to a file, and create the
   release on the commit you built (its full hash, not the branch, so
   that a later commit can't move it):

   ```sh
   gh release create lys2-v<version> --repo benjaminv/lys --target <commit> \
     --latest --title "Lys <version>" --notes-file <notes> \
     <dir>/Lys-darwin-arm64.app.tar.gz \
     <dir>/lys-<version>-darwin-arm64.tar.gz \
     <dir>/*.delta \
     <dir>/update-darwin-arm64.json \
     build/server/install-server.sh build/server/install-server.ps1 \
     build/server/lys-server-<version>-*
   ```

   The server files are each platform's archive with its `.sig` and
   `.sha256`. Never pass `--prerelease` for a stable release: a
   pre-release is invisible to the app's updater and to
   `install-server.sh`.

10. Check the release: GitHub's `releases/latest` names it, its
    `update-darwin-arm64.json` has the new version, and a server `.sig`
    downloads.

11. Switch `gh` back to the account you use otherwise.

## Release notes

Public wording, for any reader: what changed for them, not how.

```markdown
## What's new

- <one bullet per change a user would notice>

## Install

Lys already installed: choose Check for Updates. Servers update from
Settings › Hosts.

New install: download Lys-darwin-arm64.app.tar.gz, unpack it, move
Lys.app to Applications, then run:

    xattr -dr com.apple.quarantine /Applications/Lys.app

Server build, on Linux or macOS:

    curl -fsSL https://raw.githubusercontent.com/benjaminv/lys/lys-v2/scripts/install-server.sh | sh
```

## Compatibility

Lys is released, so changes keep older apps, servers and config files
working: `proto.Version` goes up only for a breaking change to the
protocol, not for a new optional field or frame.
