"""Negative checks against the reviewed inventory in every package job."""
import json
from pathlib import Path
import tempfile

from notices import SOURCES, UI, check, documents, toolchain_license

with tempfile.TemporaryDirectory() as tmp:
    base = Path(tmp)
    (base / "LICENSE").write_bytes(b"formula")
    if toolchain_license(base / "libexec") != b"formula":
        raise SystemExit("missing Homebrew toolchain license")
    (base / "libexec").mkdir()
    (base / "libexec/LICENSE").write_bytes(b"bundled")
    if toolchain_license(base / "libexec") != b"bundled":
        raise SystemExit("ignored bundled toolchain license")
    try:
        toolchain_license(base / "other")
    except SystemExit:
        pass
    else:
        raise SystemExit("accepted unrelated parent license")

expected = set((SOURCES / "inventory.lock").read_text().splitlines())
for change, actual in [("added", expected | {"unreviewed@1"}),
                       ("missing", expected - {"hls.js@1.7.3"})]:
    try:
        check(actual, expected)
    except SystemExit as error:
        print(f"ok   {change} dependency rejected ({error})")
    else:
        raise SystemExit(f"accepted {change} dependency")


# A missing license must fail even while reviewing a new inventory.
with tempfile.TemporaryDirectory() as tmp:
    try:
        documents(Path(tmp))
    except SystemExit as error:
        print(f"ok   missing license rejected ({error})")
    else:
        raise SystemExit("accepted module with no license")

text = (UI / "THIRD-PARTY-NOTICES.txt").read_text()
for package in json.loads((UI / "ui-licenses.json").read_text()):
    if package["name"] + "@" + package["version"] not in text:
        raise SystemExit("missing web attribution for " + package["name"])
for credit in ("Brightcove", "Dailymotion", "Cole Bemis", "Twemoji", "Apache License", "SIL OPEN FONT LICENSE"):
    if credit not in text:
        raise SystemExit("missing web credit: " + credit)
print("ok   web credits and bundled UI packages")
