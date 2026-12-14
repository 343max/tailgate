# Releasing Tailgate

Releases are built locally on Apple silicon with Xcode 27, signed with the
Developer ID Application certificate, notarized by Apple, and published as a
notarized DMG on GitHub. The Homebrew tap points at that DMG.

## One-time setup

Store a notarytool keychain profile on the release Mac:

```sh
xcrun notarytool store-credentials tailgate-notary \
  --apple-id <your Apple ID> \
  --team-id ATMW4AU45H \
  --password <app-specific password>
```

Verify it works:

```sh
xcrun notarytool history --keychain-profile tailgate-notary
```

The release script expects these remotes:

- `github` → `github.com/343max/tailgate`
- `343max/homebrew-tailgate` → the tap repository (created separately on GitHub)

## Releasing a version

1. Update `MARKETING_VERSION` in `app/project.yml` (and commit the bump).
2. Push `main` to `github`.
3. Build and notarize locally:

   ```sh
   scripts/release.sh 0.1.0
   ```

   This runs `make check`, builds the Go helper with the release version
   injected, archives and Developer ID-signs `Tailgate.app`, notarizes and
   staples the app, builds and signs the DMG, notarizes and staples the DMG,
   and writes `dist/Tailgate-<version>.dmg` plus its SHA-256 file.

4. Publish the tag, GitHub release, and tap update:

   ```sh
   scripts/release.sh 0.1.0 --publish
   ```

   This tags `v0.1.0`, pushes the tag to `github`, creates the GitHub release
   with `--generate-notes`, and updates `Casks/tailgate.rb` in
   `343max/homebrew-tailgate`.

Override `NOTARY_PROFILE` if you stored the notarytool profile under another
name. Override `SIGN_IDENTITY` if the Developer ID certificate changes.

## Verifying locally

```sh
codesign --verify --deep --strict --verbose=2 /Applications/Tailgate.app
spctl --assess --type execute --verbose=2 /Applications/Tailgate.app
xcrun stapler validate dist/Tailgate-0.1.0.dmg
shasum -a 256 -c dist/Tailgate-0.1.0.dmg.sha256
brew audit --cask --strict 343max/tailgate/tailgate
```
