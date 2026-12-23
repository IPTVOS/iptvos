# Package attribution inputs

Run `panel/scripts/check-package.sh amd64` and `arm64` in the CI image.
Each job builds the UI and the Go programs, checks the Caddy archive, then
reads the executables with `go version -m`. Module source downloads must
match the compiled h1 sums. Go toolchain patches appear in the notices.
The inventory tracks Go major/minor, npm and Go module versions, and font
bytes. Both delivery formats currently have the same dependency set.

The UI notices are embedded before compilation and served from
`/static/THIRD-PARTY-NOTICES.txt`. The package index and LICENSES directory
also cover executable dependencies. The collector includes nested license
and attribution files conservatively, including some for unused code.

For a deliberate dependency change, run `python3 panel/scripts/notices.py
<staged-package> --inventory <candidate>` with the matching UI build and
node_modules. Review the difference with inventory.lock and verify sources,
attributions, and any additional obligations before updating the lock.
Missing license text blocks packaging even in candidate mode.

Sources supplementing files shipped with the upstream packages:

- [Apache 2.0](https://www.apache.org/licenses/LICENSE-2.0.txt) for hls.js,
  whose distributed license contains the notices and a short header.
- [Victory v37.3.6](https://github.com/FormidableLabs/victory/tree/v37.3.6)
  for victory-vendor, which lacks the root MIT text in npm.
- [Sora OFL](https://github.com/google/fonts/blob/main/ofl/sora/OFL.txt)
  for the logo subset. Storefront credits come from the embedded fonts folder.
- The hls.js minified source map names its nested npm packages. The texts in
  hls/ come from the corresponding npm tarballs verified against the
  [v1.7.3 lock](https://github.com/video-dev/hls.js/blob/v1.7.3/package-lock.json).
  The inline regenerator-runtime comment points to the
  [Babel helpers license](https://github.com/babel/babel/blob/main/packages/babel-helpers/LICENSE).

The main installer uses Ubuntu packages for PostgreSQL, Redis and FFmpeg.
An extra stream server installs FFmpeg via apt if missing. Development Compose
uses separate postgres:18-alpine and redis:7-alpine images.
A failed download or checksum stops installation before replacement.
