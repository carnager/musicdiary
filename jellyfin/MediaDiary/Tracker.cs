using MediaBrowser.Controller.Entities;
using MediaBrowser.Controller.Events;
using MediaBrowser.Controller.Library;
using Microsoft.Extensions.Hosting;

namespace MediaDiary;

public sealed class PlaybackEvents(Tracker tracker)
    : IEventConsumer<PlaybackStartEventArgs>, IEventConsumer<PlaybackProgressEventArgs>, IEventConsumer<PlaybackStopEventArgs>
{
    public Task OnEvent(PlaybackStartEventArgs e)
    {
        tracker.Start(e, DateTime.UtcNow);
        return Task.CompletedTask;
    }

    public Task OnEvent(PlaybackProgressEventArgs e)
    {
        // Jellyfin makes up a report every second while a player is silent.
        if (!e.IsAutomated)
        {
            tracker.Progress(e, DateTime.UtcNow);
        }

        return Task.CompletedTask;
    }

    public Task OnEvent(PlaybackStopEventArgs e)
    {
        tracker.Stop(e, DateTime.UtcNow);
        return Task.CompletedTask;
    }
}

/// <summary>Follows playback in every session and decides what goes into the diary.</summary>
public sealed class Tracker(Outbox outbox) : IHostedService
{
    /// <summary>The diary drops a silent player after 90 minutes.</summary>
    private static readonly TimeSpan _refresh = TimeSpan.FromMinutes(10);

    private readonly Lock _lock = new();
    private readonly Dictionary<(string Session, Guid User), Active> _plays = [];
    private readonly Dictionary<(string Session, Guid User), (Guid Item, DateTime At)> _ended = [];

    public Task StartAsync(CancellationToken cancellationToken) => Task.CompletedTask;

    public Task StopAsync(CancellationToken cancellationToken)
    {
        lock (_lock)
        {
            foreach (var (key, active) in _plays)
            {
                Finish(key.User, active, DateTime.UtcNow);
            }

            _plays.Clear();
        }

        return Task.CompletedTask;
    }

    internal void Start(PlaybackProgressEventArgs e, DateTime now)
    {
        lock (_lock)
        {
            foreach (var key in Keys(e))
            {
                // Some players go on to the next item without a stop.
                End(key, now);
                Begin(key, e, now);
            }
        }
    }

    internal void Progress(PlaybackProgressEventArgs e, DateTime now)
    {
        lock (_lock)
        {
            foreach (var key in Keys(e))
            {
                if (!_plays.TryGetValue(key, out var active) || active.Play.Item != e.Item.Id)
                {
                    // A last report may arrive just after the stop. Otherwise
                    // the plugin was switched on during playback.
                    if (_ended.TryGetValue(key, out var ended) && ended.Item == e.Item.Id && now - ended.At < TimeSpan.FromSeconds(15))
                    {
                        continue;
                    }

                    End(key, now);
                    Begin(key, e, now);
                    continue;
                }

                var play = active.Play;
                var paused = play.Paused;
                play.Move(now, Time(e.PlaybackPositionTicks) ?? TimeSpan.Zero, e.IsPaused);
                if (paused != play.Paused || (!play.Music && !play.Paused && now - play.Announced >= _refresh))
                {
                    Announce(key.User, play, now);
                }
            }
        }
    }

    internal void Stop(PlaybackStopEventArgs e, DateTime now)
    {
        lock (_lock)
        {
            foreach (var key in Keys(e))
            {
                if (_plays.TryGetValue(key, out var active) && active.Play.Item == e.Item.Id)
                {
                    active.Play.Move(now, Time(e.PlaybackPositionTicks), true);
                    End(key, now);
                }
            }
        }
    }

    private static IEnumerable<(string Session, Guid User)> Keys(PlaybackProgressEventArgs e) =>
        e.Item is null || e.Session is null ? [] : e.Users.Select(u => (e.Session.Id, u.Id));

    private static TimeSpan? Time(long? ticks) => ticks is long t ? TimeSpan.FromTicks(t) : null;

    private void Begin((string Session, Guid User) key, PlaybackProgressEventArgs e, DateTime now)
    {
        var item = e.Item;
        var music = Metadata.IsMusic(item);
        if ((!music && !Metadata.IsVideo(item)) || !outbox.Wants(key.User, music) || Metadata.Of(item) is not { } media)
        {
            return;
        }

        var runtime = Time(e.MediaInfo?.RunTimeTicks ?? item.RunTimeTicks) ?? TimeSpan.Zero;
        var play = new Play(item.Id, music, media, runtime, now, Time(e.PlaybackPositionTicks) ?? TimeSpan.Zero, e.IsPaused);
        _plays[key] = new(play, item);
        Announce(key.User, play, now);
    }

    private void End((string Session, Guid User) key, DateTime now)
    {
        if (_plays.Remove(key, out var active))
        {
            _ended[key] = (active.Play.Item, now);
            Finish(key.User, active, now);
        }
    }

    private void Announce(Guid user, Play play, DateTime now)
    {
        play.Announced = now;
        if (!play.Music)
        {
            outbox.Playback(user, play.Paused ? "pause" : "start", play.Media, play.Percent);
        }
        else if (!play.Paused)
        {
            outbox.NowPlaying(user, play.Media);
        }
    }

    private void Finish(Guid user, Active active, DateTime now)
    {
        var play = active.Play;
        if (play.Music)
        {
            if (play.Listened)
            {
                outbox.Add(user, [new() { Kind = "listen", At = new DateTimeOffset(play.Started).ToUnixTimeSeconds(), Body = play.Media }]);
            }
        }
        else if (play.Watched)
        {
            var at = new DateTimeOffset(now).ToUnixTimeSeconds();
            outbox.Add(user,
            [
                new() { Kind = "watch", At = at, Body = play.Media },
                .. Metadata.Others(active.Item).Select(m => new Entry { Kind = "history", At = at, Body = m }),
            ]);
        }
        else
        {
            outbox.Playback(user, "stop", play.Media, play.Percent);
        }
    }

    private sealed record Active(Play Play, BaseItem Item);
}
