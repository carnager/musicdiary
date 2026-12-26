#!/usr/bin/env python3
"""Packs the Jellyfin plugin and writes the repository file for it.

    pack.py VERSION DOWNLOAD_URL

DOWNLOAD_URL is the address the zip will be downloaded from, without its name.
Both files end up in dist/.
"""

import datetime
import hashlib
import json
import pathlib
import subprocess
import sys
import zipfile

version, url = sys.argv[1], sys.argv[2].rstrip("/")
here = pathlib.Path(__file__).resolve().parent
dist = here / "dist"
dist.mkdir(exist_ok=True)

subprocess.run(
    ["dotnet", "build", "-c", "Release", f"-p:Version={version}", here / "MediaDiary"], check=True
)
dll = "Jellyfin.Plugin.MediaDiary.dll"
archive = dist / f"jellyfin-mediadiary-{version}.zip"
with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED) as z:
    z.write(here / "MediaDiary/bin/Release/net10.0" / dll, dll)

plugin = {
    "guid": "c1a49f76-d8cf-4995-906b-893853add4bc",
    "name": "mediadiary",
    "overview": "Log music, movies and TV shows in your mediadiary",
    "description": "Sends what your users play to a self-hosted mediadiary. "
    "Each user can log music, movies and TV shows, or both.",
    "owner": "carnager",
    "category": "General",
    "versions": [
        {
            "version": f"{version}.0",
            "changelog": f"See https://github.com/carnager/musicdiary/releases/tag/v{version}",
            "targetAbi": "12.0.0.0",
            "sourceUrl": f"{url}/{archive.name}",
            "checksum": hashlib.md5(archive.read_bytes()).hexdigest(),
            "timestamp": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        }
    ],
}
(dist / "jellyfin.json").write_text(json.dumps([plugin], indent=2) + "\n")
