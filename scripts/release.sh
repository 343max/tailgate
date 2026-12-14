#!/usr/bin/env bash
# Build, sign, notarize, and optionally publish a Tailgate release.
#
# Usage:
#   scripts/release.sh <version>             # build artifacts into dist/
#   scripts/release.sh <version> --publish   # also tag, publish on GitHub, update the Homebrew tap
#
# Environment overrides:
#   NOTARY_PROFILE      notarytool keychain profile (default: tailgate-notary)
#   SIGN_IDENTITY       Developer ID Application identity (default: Max von Webel's)
#   GITHUB_REPOSITORY   GitHub source repository (default: 343max/tailgate)
#   TAP_REPOSITORY      Homebrew tap repository (default: 343max/homebrew-tailgate)
#   CASK_URL_TEMPLATE   cask download URL (default: GitHub releases for GITHUB_REPOSITORY)

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

NOTARY_PROFILE="${NOTARY_PROFILE:-tailgate-notary}"
SIGN_IDENTITY="${SIGN_IDENTITY:-Developer ID Application: Max von Webel (ATMW4AU45H)}"
GITHUB_REPOSITORY="${GITHUB_REPOSITORY:-343max/tailgate}"
TAP_REPOSITORY="${TAP_REPOSITORY:-343max/homebrew-tailgate}"
TEAM_ID="ATMW4AU45H"
BUILD_DIR="$ROOT/build/release"
DIST_DIR="$ROOT/dist"
CASK_URL_TEMPLATE="${CASK_URL_TEMPLATE:-https://github.com/${GITHUB_REPOSITORY}/releases/download/v#{version}/Tailgate-#{version}.dmg}"

die() {
  echo "release: $*" >&2
  exit 1
}

usage() {
  sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'
}

VERSION=""
PUBLISH=0
for arg in "$@"; do
  case "$arg" in
    --publish) PUBLISH=1 ;;
    -h|--help) usage; exit 0 ;;
    -*) die "unknown option: $arg" ;;
    *)
      [ -z "$VERSION" ] || die "unexpected argument: $arg"
      VERSION="$arg"
      ;;
  esac
done
[ -n "$VERSION" ] || { usage >&2; exit 2; }
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "version must look like 1.2.3 (got '$VERSION')"
TAG="v$VERSION"

[ "$(uname -s)" = "Darwin" ] || die "macOS is required to build and sign Tailgate.app"
for tool in git make go xcodegen xcodebuild codesign xcrun ditto hdiutil shasum; do
  command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
done

# Keep the version in app/project.yml and the release tag in sync.
grep -Eq "^[[:space:]]*MARKETING_VERSION: \"${VERSION}\"$" app/project.yml \
  || die "app/project.yml MARKETING_VERSION does not match $VERSION"

if ! git diff --quiet || ! git diff --cached --quiet || [ -n "$(git ls-files --others --exclude-standard)" ]; then
  die "working tree is not clean; commit or stash changes before releasing"
fi

if git rev-parse --verify --quiet "refs/tags/$TAG" >/dev/null; then
  die "tag $TAG already exists locally"
fi

if [ "$PUBLISH" -eq 1 ]; then
  [ "$(git branch --show-current)" = "main" ] || die "--publish must run from main"
  git remote get-url github >/dev/null 2>&1 || die "git remote 'github' is not configured"
  command -v gh >/dev/null 2>&1 || die "gh is required for --publish"
  gh auth status >/dev/null 2>&1 || die "gh is not authenticated"
  REMOTE_MAIN="$(git ls-remote github refs/heads/main | awk '{print $1}')"
  [ "$REMOTE_MAIN" = "$(git rev-parse HEAD)" ] \
    || die "main is not pushed to github; push it before publishing"
  if [ -n "$(git ls-remote --tags github "refs/tags/$TAG")" ]; then
    die "tag $TAG already exists on github"
  fi
fi

security find-identity -v -p codesigning | grep -Fq "\"$SIGN_IDENTITY\"" \
  || die "signing identity not found in keychain: $SIGN_IDENTITY"
xcrun notarytool history --keychain-profile "$NOTARY_PROFILE" >/dev/null 2>&1 \
  || die "notarytool keychain profile '$NOTARY_PROFILE' is missing or unusable (run: xcrun notarytool store-credentials $NOTARY_PROFILE)"

echo "==> Checking and testing"
make check

echo "==> Building Go helper $VERSION"
make build VERSION="$VERSION"
[ "$(./tailgate version)" = "tailgate $VERSION (protocol 1)" ] \
  || die "helper version mismatch: $(./tailgate version)"

echo "==> Archiving Tailgate.app $VERSION"
rm -rf "$BUILD_DIR"
mkdir -p "$BUILD_DIR" "$DIST_DIR"
BUILD_NUMBER="$(git rev-list --count HEAD)"
xcodegen generate --spec app/project.yml >/dev/null
if ! xcodebuild \
  -project app/Tailgate.xcodeproj \
  -scheme Tailgate \
  -configuration Release \
  -archivePath "$BUILD_DIR/Tailgate.xcarchive" \
  -derivedDataPath "$BUILD_DIR/DerivedData" \
  ARCHS=arm64 \
  ONLY_ACTIVE_ARCH=NO \
  MARKETING_VERSION="$VERSION" \
  CURRENT_PROJECT_VERSION="$BUILD_NUMBER" \
  CODE_SIGN_STYLE=Manual \
  DEVELOPMENT_TEAM="$TEAM_ID" \
  CODE_SIGN_IDENTITY="Developer ID Application" \
  CODE_SIGN_INJECT_BASE_ENTITLEMENTS=NO \
  archive >"$BUILD_DIR/archive.log" 2>&1; then
  tail -n 120 "$BUILD_DIR/archive.log" >&2
  die "xcodebuild archive failed (full log: $BUILD_DIR/archive.log)"
fi

cat >"$BUILD_DIR/ExportOptions.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>method</key>
  <string>developer-id</string>
  <key>signingStyle</key>
  <string>manual</string>
  <key>teamID</key>
  <string>$TEAM_ID</string>
  <key>signingCertificate</key>
  <string>Developer ID Application</string>
</dict>
</plist>
EOF

if ! xcodebuild \
  -exportArchive \
  -archivePath "$BUILD_DIR/Tailgate.xcarchive" \
  -exportPath "$BUILD_DIR/export" \
  -exportOptionsPlist "$BUILD_DIR/ExportOptions.plist" \
  >"$BUILD_DIR/export.log" 2>&1; then
  tail -n 120 "$BUILD_DIR/export.log" >&2
  die "xcodebuild export failed (full log: $BUILD_DIR/export.log)"
fi

APP="$BUILD_DIR/export/Tailgate.app"
[ -d "$APP" ] || die "export did not produce Tailgate.app"

INFO_PLIST="$APP/Contents/Info.plist"
BUNDLE_VERSION="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$INFO_PLIST")"
BUNDLE_BUILD="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleVersion' "$INFO_PLIST")"
[ "$BUNDLE_VERSION" = "$VERSION" ] || die "app version is $BUNDLE_VERSION, expected $VERSION"
[ "$BUNDLE_BUILD" = "$BUILD_NUMBER" ] || die "app build number is $BUNDLE_BUILD, expected $BUILD_NUMBER"
[ "$("$APP/Contents/Helpers/tailgate" version)" = "tailgate $VERSION (protocol 1)" ] \
  || die "embedded helper has the wrong version"

for signed in "$APP" "$APP/Contents/Helpers/tailgate"; do
  codesign --verify --deep --strict --verbose=2 "$signed"
  codesign -dvv "$signed" 2>&1 | grep -Fq "Authority=$SIGN_IDENTITY" \
    || die "$signed is not signed with $SIGN_IDENTITY"
  codesign -dvv "$signed" 2>&1 | grep -Fq "TeamIdentifier=$TEAM_ID" \
    || die "$signed has the wrong team identifier"
done

notarize() {
  local artifact="$1" label="$2"
  local result="$BUILD_DIR/notary-$label.json"
  echo "==> Notarizing $label"
  if ! xcrun notarytool submit "$artifact" --keychain-profile "$NOTARY_PROFILE" --wait --output-format json >"$result" 2>"$BUILD_DIR/notary-$label.err"; then
    cat "$result" "$BUILD_DIR/notary-$label.err" >&2 || true
    die "notarytool submission failed for $label"
  fi
  local status
  status="$(/usr/bin/plutil -extract status raw -o - "$result" 2>/dev/null || true)"
  if [ "$status" != "Accepted" ]; then
    cat "$result" >&2
    local submission
    submission="$(/usr/bin/plutil -extract id raw -o - "$result" 2>/dev/null || true)"
    if [ -n "$submission" ]; then
      xcrun notarytool log "$submission" --keychain-profile "$NOTARY_PROFILE" >&2 || true
    fi
    die "notarization of $label was not accepted (status: ${status:-unknown})"
  fi
}

echo "==> Notarizing app"
ditto -c -k --keepParent "$APP" "$BUILD_DIR/Tailgate.zip"
notarize "$BUILD_DIR/Tailgate.zip" app
xcrun stapler staple "$APP"
xcrun stapler validate "$APP"
codesign --verify --deep --strict --verbose=2 "$APP"
spctl --assess --type execute --verbose=2 "$APP"

echo "==> Building DMG"
STAGING="$BUILD_DIR/dmg"
mkdir -p "$STAGING"
ditto "$APP" "$STAGING/Tailgate.app"
ln -s /Applications "$STAGING/Applications"
DMG="$DIST_DIR/Tailgate-$VERSION.dmg"
rm -f "$DMG" "$DMG.sha256"
hdiutil create -volname "Tailgate $VERSION" -srcfolder "$STAGING" -ov -format UDZO "$DMG" >/dev/null
codesign --force --timestamp --sign "$SIGN_IDENTITY" "$DMG"
codesign --verify --verbose=2 "$DMG"

echo "==> Notarizing DMG"
notarize "$DMG" dmg
xcrun stapler staple "$DMG"
xcrun stapler validate "$DMG"
spctl --assess --type open --context context:primary-signature --verbose=2 "$DMG"

(cd "$DIST_DIR" && shasum -a 256 "Tailgate-$VERSION.dmg" >"Tailgate-$VERSION.dmg.sha256")
SHA256="$(awk '{print $1}' "$DMG.sha256")"
echo "==> Artifacts ready"
echo "    $DMG"
echo "    sha256 $SHA256"

if [ "$PUBLISH" -ne 1 ]; then
  echo "Run again with --publish to tag, create the GitHub release, and update the Homebrew tap."
  exit 0
fi

if [ "$(git branch --show-current)" != "main" ]; then
  die "refusing to publish from a non-main branch"
fi

echo "==> Tagging $TAG and publishing GitHub release"
git tag -a "$TAG" -m "Tailgate $VERSION"
git push github "$TAG"
gh release create "$TAG" \
  "$DMG" \
  "$DMG.sha256" \
  --repo "$GITHUB_REPOSITORY" \
  --title "Tailgate $VERSION" \
  --generate-notes \
  --verify-tag

echo "==> Updating Homebrew tap $TAP_REPOSITORY"
TAP_DIR="$(mktemp -d)"
cleanup() { rm -rf "$TAP_DIR"; }
trap cleanup EXIT
gh repo clone "$TAP_REPOSITORY" "$TAP_DIR" -- --depth 1 >/dev/null 2>&1 \
  || die "could not clone tap repository $TAP_REPOSITORY"
mkdir -p "$TAP_DIR/Casks"
cat >"$TAP_DIR/Casks/tailgate.rb" <<EOF
cask "tailgate" do
  version "$VERSION"
  sha256 "$SHA256"

  url "$CASK_URL_TEMPLATE"
  name "Tailgate"
  desc "Publish local HTTP(S) upstreams as browser-trusted HTTPS on a tailnet"
  homepage "https://github.com/$GITHUB_REPOSITORY"

  livecheck do
    url :url
    strategy :github_latest
  end

  depends_on macos: ">= :golden_gate"
  depends_on arch: :arm64

  app "Tailgate.app"
  binary "#{appdir}/Tailgate.app/Contents/Helpers/tailgate"

  uninstall quit: "de.343max.tailgate"

  zap trash: [
    "~/Library/Application Support/de.343max.tailgate",
    "~/Library/Caches/de.343max.tailgate",
    "~/Library/Preferences/de.343max.tailgate.plist",
    "~/Library/Saved Application State/de.343max.tailgate.savedState",
  ]
end
EOF
git -C "$TAP_DIR" add Casks/tailgate.rb
if git -C "$TAP_DIR" diff --cached --quiet; then
  echo "    cask already up to date"
else
  git -C "$TAP_DIR" -c user.name="$(git config user.name)" -c user.email="$(git config user.email)" \
    commit -m "tailgate: update cask to $VERSION"
  git -C "$TAP_DIR" push
fi

echo "==> Released Tailgate $VERSION"
