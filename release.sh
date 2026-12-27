#!/bin/sh
# Builds the files for a release into dist/release: one per kind of Mac, and the Homebrew formula that points at them.
# It uploads nothing.
set -e
cd "$(dirname "$0")"
version=$(sed -n 's/^	version = "\(.*\)"/\1/p' doctor.go)
out=dist/release
mkdir -p "$out"
for arch in arm64 amd64; do
  work=$(mktemp -d)
  CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -trimpath -ldflags="-s -w" -o "$work/use-profile" .
  cp LICENSE README.md "$work"
  tar -czf "$out/use-profile-$version-mac-$arch.tar.gz" -C "$work" use-profile LICENSE README.md
  rm -r "$work"
done
sum() { shasum -a 256 "$out/use-profile-$version-mac-$1.tar.gz" | cut -d' ' -f1; }
url="https://github.com/codeHokage1/use-profile/releases/download/v$version/use-profile-$version-mac"
cat > "$out/use-profile.rb" <<RUBY
class UseProfile < Formula
  desc "Use different Claude accounts and tool logins side by side"
  homepage "https://github.com/codeHokage1/use-profile"
  version "$version"
  license "MIT"
  depends_on :macos

  on_arm do
    url "$url-arm64.tar.gz"
    sha256 "$(sum arm64)"
  end
  on_intel do
    url "$url-amd64.tar.gz"
    sha256 "$(sum amd64)"
  end

  def install
    bin.install "use-profile"
  end

  def caveats
    <<~EOS
      To set it up, or to finish an update, run:
        use-profile install
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/use-profile version")
  end
end
RUBY
ls -l "$out"
