# Release checklist

## Version and scope

- Patch for fixes, minor for new functionality without a data-format break, major for a break. The commands below use `vX.Y.Z` for the new version.
- Use stable tags in the form `vMAJOR.MINOR.PATCH`. The tag is the version source; `update.go` receives `releaseTag` and `releaseRepo` at build time. Do not hardcode a release number in the application.
- Each version has its own `## [X.Y.Z]` entry in `CHANGELOG.md` and a link to its release at the end of that file. The release notes are taken from the entry, so it must be there before the tag.
- Keep unrelated local changes out of a release unless they have been explicitly reviewed and included in the changelog.

## Before tagging

1. Review the diff and confirm no data directory, credentials, chat logs, private paths, or local binaries are tracked.
2. Run the server and native checks, including the new workspace tests:

   ```powershell
   go vet .
   go test -timeout 5m .
   go vet -C native .
   go test -C native -timeout 5m .
   ```

   A local Windows SAPI error (`0x8004503a`) has been observed in `TestVoice` in restricted test environments; do not suppress unrelated failures or mark that test as passed. Verify speech on a normal Windows machine before publishing.
3. Open the built window with a separate example data folder on port 4331. Confirm Canvas, Brain, Develop, permission cards and settings, including a small window and existing drafts. Do not send requests to a real AI account from tests.
4. Review the README, `CHANGELOG.md`, the screenshots and `docs/index.html`. The GitHub Pages site is served from `main` / `docs`; if the repository Pages configuration differs, verify it in GitHub Settings before publishing. The download button always points to the latest published release, never an uncreated tag.
5. Confirm the version tag does not already exist. Never overwrite a published tag or release asset.

## Package contract

The Windows CI job builds both executables, verifies the built version, archives and checks the root entries, and generates a SHA-256 checksum. The archive must be named **`sketchback-windows.zip`** and contain both `sketchback.exe` and `sketchback-window.exe` at its root. These names are required by the existing automatic updater. Do not rename the archive or put executables in a nested directory.

The release job runs only for a stable version tag after all checks pass. It extracts the matching version entry from `CHANGELOG.md`, then publishes the archive and checksum together. The app validates the GitHub asset digest before installing the new binaries. User data remains separate.

## Publish (only after explicit release approval)

Review and commit the intended files, then push the approved `main` commit. Once the main build is green, create and push a **new** annotated tag on that reviewed commit:

```powershell
git tag -a vX.Y.Z -m "Sketchback vX.Y.Z"
git push origin vX.Y.Z
```

Check Actions and the release assets afterwards, then verify the download link, the version command (`.\sketchback.exe version`), and the Pages deployment. If publishing fails, investigate the workflow before retrying. Do not move an already-published tag; fix the issue in a new patch version.
