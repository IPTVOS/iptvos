"""Collect notices from the staged Linux executables and their embedded UI."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

PANEL = Path(__file__).resolve().parents[1]
SOURCES = PANEL / "scripts/attribution"
UI = PANEL / "internal/web/admin_dist"
NPM = PANEL / "ui/node_modules"
DOC = re.compile(r"^(licen[cs]e|copying|notice|copyright|patents|authors)([._-].*)?$", re.I)


def go(*args, **env):
    return subprocess.check_output(["go", *args], cwd=scratch, text=True,
                                   env={**os.environ, **env}).strip()


def require(test, message):
    if not test:
        raise SystemExit("notices: " + message)


def record(component, target, source, files):
    require(files, "no license for " + component)
    if browser:
        browser_text.append(f"{component} ({source})")
        browser_text.extend(data.decode("utf-8") for data in dict.fromkeys(files.values()))
        return
    key = hashlib.sha256(component.encode()).hexdigest()[:16]
    directory = output / "LICENSES" / key
    directory.mkdir(parents=True, exist_ok=True)
    links = []
    for name, data in sorted(files.items()):
        require(data.strip(), f"empty {component}/{name}")
        dest = directory / name
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_bytes(data)
        links.append(f"[{name}]({dest.relative_to(output).as_posix().replace(' ', '%20')})")
    rows.add(f"- `{component}` in `{target}` ([source]({source})) — " + ", ".join(links))
    # Report the exact Go patch version but allow toolchain patch updates.
    inventory.add(re.sub(r"^(go1[.]\d+)[.]\d+$", r"\1", component))


def documents(root):
    files = {}
    for path in root.rglob("*"):
        if path.is_file() and DOC.fullmatch(path.name) and not path.is_symlink():
            files[str(path.relative_to(root))] = path.read_bytes()
    require(any(re.match("licen[cs]e|copying", n, re.I) for n in files),
            "missing root license in " + str(root))
    return files


def toolchain_license(root):
    # Homebrew puts the license next to its libexec GOROOT.
    license_path = root / "LICENSE"
    if root.name == "libexec" and not license_path.exists():
        license_path = root.parent / "LICENSE"
    require(license_path.is_file(), "missing Go license in " + str(root))
    return license_path.read_bytes()


def binaries():
    deps = {}
    for binary in sorted((output / "bin").iterdir()):
        target = prefix + binary.name
        lines = go("version", "-m", str(binary)).splitlines()
        version = lines[0].split()[-1]
        require(re.fullmatch(r"go1\.\d+(\.\d+)?", version), "unknown toolchain " + version)
        root = Path(go("env", "GOROOT", GOTOOLCHAIN=version))
        runtime = {"LICENSE": toolchain_license(root)}
        for path in (root / "src").rglob("*"):
            if path.is_file() and DOC.fullmatch(path.name) and "testdata" not in path.parts:
                runtime[str(path.relative_to(root))] = path.read_bytes()
        record(version, target, "https://go.dev/dl/#" + version, runtime)
        found = set()
        for line in lines[1:]:
            fields = line.split()
            if not fields:
                continue
            if fields[0] == "=>":
                require(fields[1] in ("..", "../"), "unreviewed replacement " + line)
            if fields[0] != "dep" or fields[1] == "github.com/IPTVOS/iptvos":
                continue
            require(len(fields) == 4 and fields[3].startswith("h1:"), "missing module hash " + line)
            _, module, ver, digest = fields
            key = module + "@" + ver
            found.add(key)
            deps.setdefault((key, digest), set()).add(target)
        require(found, "no linked dependencies for " + target)
        if binary.name == "caddy":
            require("github.com/caddyserver/caddy/v2@v2.11.9" in found, "unexpected Caddy")
    for (key, digest), targets in sorted(deps.items()):
        info = json.loads(go("mod", "download", "-json", key))
        require(info["Sum"] == digest, "Go source mismatch " + key)
        record(key, ", ".join(sorted(targets)), "https://pkg.go.dev/" + key,
               documents(Path(info["Dir"])))


def web():
    packages = json.loads((UI / "ui-licenses.json").read_text())
    target = prefix + "iptv-core (web UI)"
    for package in packages:
        name, version = package["name"], package["version"]
        key = name + "@" + version
        files = {}
        if key == "victory-vendor@37.3.6":
            files["LICENSE"] = (SOURCES / "Victory.txt").read_bytes()
        else:
            require(package.get("text"), "missing Vite license " + key)
            files["LICENSE"] = package["text"].encode()
        root = NPM / name
        if root.exists() and json.loads((root / "package.json").read_text())["version"] == version:
            for path in root.rglob("*"):
                if path.is_file() and DOC.fullmatch(path.name) and "node_modules" not in path.relative_to(root).parts:
                    files["upstream/" + str(path.relative_to(root))] = path.read_bytes()
        record(key, target, f"https://www.npmjs.com/package/{name}/v/{version}", files)

    portal = PANEL / "internal/xtream/portal"
    require((portal / "hls.min.js").read_bytes() == (NPM / "hls.js/dist/hls.min.js").read_bytes(),
            "portal hls.js differs from the locked npm build")
    record("hls.js@1.7.3 (portal and UI)", target, "https://github.com/video-dev/hls.js/tree/v1.7.3",
           {"Apache-2.0.txt": (SOURCES / "Apache-2.0.txt").read_bytes(),
            "hls.LICENSE.txt": (portal / "hls.LICENSE.txt").read_bytes()})
    # hls.js ships prebundled code. Its own dependencies are invisible to Vite.
    hls = NPM / "hls.js"
    versions = json.loads((hls / "package.json").read_text())["devDependencies"]
    sources = json.loads((hls / "dist/hls.min.js.map").read_text())["sources"]
    bundled = set()
    for source in sources:
        match = re.search(r"node_modules/((?:@[^/]+/)?[^/]+)/", source)
        if match:
            bundled.add(match[1])
    for name in sorted(bundled):
        version = versions[name]
        key = name + "@" + version
        doc = SOURCES / "hls" / (key.replace("/", "_") + ".txt")
        record(key + " (hls.js)", target, f"https://www.npmjs.com/package/{name}/v/{version}",
               {"LICENSE": doc.read_bytes()})
    record("regenerator-runtime (hls.js)", target, "https://github.com/babel/babel/tree/main/packages/babel-helpers",
           {"LICENSE": (SOURCES / "hls/regenerator-runtime.txt").read_bytes()})
    fonts = PANEL / "internal/storefront/site/assets/fonts"
    record("Storefront fonts", target, "https://fontsource.org/",
           {"LICENSES.md": (fonts / "LICENSES.md").read_bytes(),
            "OFL.txt": (NPM / "@fontsource-variable/inter/LICENSE").read_bytes()})
    record("Sora (logo subset)", target, "https://github.com/google/fonts/tree/main/ofl/sora",
           {"OFL.txt": (SOURCES / "Sora.txt").read_bytes()})
    for font in [*fonts.glob("*.woff2"), *UI.rglob("*.woff2")]:
        location = "storefront" if font.parent == fonts else "ui"
        name = re.sub(r"-[\w-]{8}\.woff2$", ".woff2", font.name) if font.parent == UI / "assets" else font.name
        inventory.add(f"font {location}/{name} " + hashlib.sha256(font.read_bytes()).hexdigest())
    for name, pattern in [("@fontsource-variable/inter", "inter-*.woff2"),
                          ("country-flag-emoji-polyfill", "TwemojiCountryFlags*.woff2")]:
        require(any(p["name"] == name for p in packages), name)
        for font in (UI / "assets").glob(pattern):
            require(any(f.read_bytes() == font.read_bytes() for f in (NPM / name).rglob("*.woff2")),
                    "unrecognized font " + font.name)
    rows.add("- Twemoji Country Flags — artwork by Twitter and other Twemoji contributors "
             "([source](https://github.com/twitter/twemoji), [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)). "
             "Font supplied by TalkJS, redistributed unchanged. UI JavaScript is bundled and minified.")


def check(actual, expected):
    require(actual == expected, f"review inventory changes: added {sorted(actual-expected)}, missing {sorted(expected-actual)}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("package", type=Path, nargs="?")
    parser.add_argument("--docker", action="store_true", help="programs live at the image root")
    parser.add_argument("--prepare-ui", action="store_true", help="write notices before embedding the UI")
    parser.add_argument("--inventory", type=Path, help="write a candidate for review instead of checking")
    args = parser.parse_args()
    inventory, rows = set(), set()
    prefix = "/" if args.docker else "bin/"
    browser = args.prepare_ui
    if browser:
        browser_text = ["Third-party notices for the web interface"]
        web()
        (UI / "THIRD-PARTY-NOTICES.txt").write_text("\n\n".join([*sorted(rows), *browser_text]))
        raise SystemExit(0)
    if not args.package:
        parser.error("package required")
    output = args.package.resolve()
    with tempfile.TemporaryDirectory() as scratch:
        binaries()
        web()
    if args.inventory:
        args.inventory.write_text("\n".join(sorted(inventory)) + "\n")
    else:
        expected = set((SOURCES / "inventory.lock").read_text().splitlines())
        check(inventory, expected)
    (output / "THIRD-PARTY-NOTICES.md").write_text("# Third-party notices\n\n" + "\n".join(sorted(rows)) + "\n")
    print(f"notices: {len(inventory)} entries, {sum(p.is_file() for p in (output / 'LICENSES').rglob('*'))} source files")
