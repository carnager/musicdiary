using System.Text.Json.Nodes;

namespace MediaDiary;

/// <summary>One user playing one item, from start to stop.</summary>
internal sealed class Play
{
    private static readonly TimeSpan _enough = TimeSpan.FromMinutes(4);

    private readonly TimeSpan _runtime;
    private DateTime _seen;
    private TimeSpan _position;

    public Play(Guid item, bool music, JsonObject media, TimeSpan runtime, DateTime now, TimeSpan position, bool paused)
    {
        (Item, Music, Media, _runtime) = (item, music, media, runtime);
        (Started, _seen, _position, Paused) = (now, now, position, paused);
    }

    public Guid Item { get; }

    public bool Music { get; }

    public JsonObject Media { get; }

    public DateTime Started { get; }

    public bool Paused { get; private set; }

    /// <summary>When the diary last heard about this play.</summary>
    public DateTime Announced { get; set; }

    /// <summary>Time spent playing. Skipping ahead does not add to it.</summary>
    public TimeSpan Played { get; private set; }

    public double Percent => _runtime > TimeSpan.Zero ? Math.Clamp(100 * (_position / _runtime), 0, 100) : 0;

    /// <summary>ListenBrainz counts half of a track or four minutes.</summary>
    public bool Listened => Played >= _enough || (_runtime > TimeSpan.Zero && Played >= _runtime / 2);

    /// <summary>The diary counts a movie or episode as watched from here on.</summary>
    public bool Watched => Percent >= 80;

    /// <summary>Takes in a report from the player. No position means the end of the item.</summary>
    public void Move(DateTime now, TimeSpan? position, bool paused)
    {
        var elapsed = now - _seen;
        var end = position ?? (_runtime > TimeSpan.Zero ? _runtime : _position + elapsed);
        var advance = end - _position;
        if (!Paused)
        {
            // Skipping back tells nothing about the time before it.
            Played += advance < TimeSpan.Zero || advance > elapsed ? elapsed : advance;
        }

        (_seen, _position, Paused) = (now, end, paused);
    }
}
