# Jellyfin plugin

See the [README](../README.md#jellyfin) for the setup.

The diary shows what is playing. A track counts after half its length or four
minutes of listening, skipped parts excluded. A movie or episode counts when
playback stops at 80% or later. Earlier stops save the position. All episodes
in a file with several are logged. Trailers, audiobooks and other videos are
ignored, and so is anything marked as played by hand.

If the diary can't be reached, finished listens and watches wait on the
Jellyfin server and are sent later with their original time.

To build it yourself, install the .NET 10 SDK and run
`python3 jellyfin/pack.py 0.0.1 http://your-host/path`. Serve the two files in
`jellyfin/dist` from that address, and add `jellyfin.json` there as the
repository. `dotnet test jellyfin/Tests` runs the tests.
