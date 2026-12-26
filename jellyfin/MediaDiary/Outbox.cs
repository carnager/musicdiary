using System.Net;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Threading.Channels;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;

namespace MediaDiary;

/// <summary>A finished listen or watch that the diary has to get.</summary>
public sealed class Entry
{
    public Guid User { get; set; }

    /// <summary>A listen, a watch that just ended or a watch for the history only.</summary>
    public string Kind { get; set; } = string.Empty;

    public long At { get; set; }

    public JsonObject Body { get; set; } = [];
}

/// <summary>
/// Sends everything in order from one place. Finished plays are kept on disk
/// until the diary has them. Live updates are sent once.
/// </summary>
public sealed class Outbox : BackgroundService
{
    private const int Limit = 10_000;

    // The diary recognizes a repeated stop for ten minutes. Later on, the
    // watch is added with its date instead.
    private const int RepeatWindow = 9 * 60;

    private readonly DiaryClient _diary;
    private readonly ILogger<Outbox> _log;
    private readonly string _file;
    private readonly Lock _lock = new();
    private readonly List<Entry> _entries = [];
    private readonly Channel<Func<CancellationToken, Task>?> _work = Channel.CreateBounded<Func<CancellationToken, Task>?>(
        new BoundedChannelOptions(500) { FullMode = BoundedChannelFullMode.DropOldest });

    public Outbox(DiaryClient diary, ILogger<Outbox> log)
    {
        (_diary, _log) = (diary, log);
        _file = Path.Combine(Plugin.Instance.DataFolderPath, "outbox.json");
        try
        {
            _entries = JsonSerializer.Deserialize<List<Entry>>(File.ReadAllText(_file)) ?? [];
        }
        catch (Exception e) when (e is FileNotFoundException or DirectoryNotFoundException)
        {
        }
        catch (JsonException e)
        {
            _log.LogError(e, "Ignoring the damaged file {File}", _file);
        }
    }

    public int Waiting(Guid user)
    {
        lock (_lock)
        {
            return _entries.Count(e => e.User == user);
        }
    }

    public bool Wants(Guid user, bool music) =>
        Plugin.Instance.Configuration.Url.Length > 0 && Plugin.Instance.Find(user) is { } a && (music ? a.Music : a.Video);

    /// <summary>Tries again now, for example after the settings changed.</summary>
    public void Wake() => _work.Writer.TryWrite(null);

    public void Add(Guid user, IEnumerable<Entry> entries)
    {
        lock (_lock)
        {
            foreach (var entry in entries)
            {
                entry.User = user;
                _entries.Add(entry);
            }

            _entries.RemoveRange(0, Math.Max(0, _entries.Count - Limit));
            Save();
        }

        Wake();
    }

    public void NowPlaying(Guid user, JsonObject track) => Live(user, true, (account, cancel) =>
        _diary.Music(account, "playing_now", new() { ["track_metadata"] = track.DeepClone() }, cancel));

    public void Playback(Guid user, string action, JsonObject media, double percent) => Live(user, false, (account, cancel) =>
        _diary.Video(account, "/scrobble/" + action, WithProgress(media, percent), cancel));

    private static JsonObject WithProgress(JsonObject media, double percent)
    {
        var body = media.DeepClone().AsObject();
        body["progress"] = Math.Round(percent, 2);
        return body;
    }

    private void Live(Guid user, bool music, Func<Account, CancellationToken, Task<HttpStatusCode>> send) => _work.Writer.TryWrite(async cancel =>
    {
        if (!Wants(user, music) || !Connected(user, music))
        {
            return;
        }

        try
        {
            var status = await send(Plugin.Instance.Find(user)!, cancel).ConfigureAwait(false);
            if ((int)status >= 400 && status != HttpStatusCode.Conflict)
            {
                _log.LogWarning("The diary answered {Status} to a playback update", (int)status);
            }
        }
        catch (HttpRequestException e)
        {
            _log.LogWarning("Playback update failed: {Reason}", e.Message);
        }
    });

    private static bool Connected(Guid user, bool music) =>
        Plugin.Instance.Find(user) is { } a && (music ? a.MusicToken : a.AccessToken).Length > 0;

    protected override async Task ExecuteAsync(CancellationToken stoppingToken)
    {
        await Task.Yield();
        var wait = TimeSpan.FromMinutes(1);
        var retry = DateTime.UtcNow;
        while (!stoppingToken.IsCancellationRequested)
        {
            try
            {
                if (DateTime.UtcNow >= retry)
                {
                    var done = await Flush(stoppingToken).ConfigureAwait(false);
                    wait = done ? TimeSpan.FromMinutes(1) : TimeSpan.FromMinutes(Math.Min(30, wait.TotalMinutes * 2));
                    retry = done ? DateTime.MaxValue : DateTime.UtcNow + wait;
                }

                using var timeout = CancellationTokenSource.CreateLinkedTokenSource(stoppingToken);
                if (retry != DateTime.MaxValue)
                {
                    timeout.CancelAfter(retry > DateTime.UtcNow ? retry - DateTime.UtcNow : TimeSpan.Zero);
                }

                Func<CancellationToken, Task>? send;
                try
                {
                    send = await _work.Reader.ReadAsync(timeout.Token).ConfigureAwait(false);
                }
                catch (OperationCanceledException) when (!stoppingToken.IsCancellationRequested)
                {
                    continue;
                }

                if (send is null)
                {
                    retry = DateTime.UtcNow;
                }
                else
                {
                    await send(stoppingToken).ConfigureAwait(false);
                }
            }
            catch (OperationCanceledException) when (stoppingToken.IsCancellationRequested)
            {
                return;
            }
            catch (Exception e)
            {
                // Jellyfin would shut down on an unhandled error here.
                _log.LogError(e, "Unexpected error");
                await Task.Delay(TimeSpan.FromSeconds(10), CancellationToken.None).ConfigureAwait(false);
            }
        }
    }

    /// <summary>Returns whether nothing is left that could be sent later.</summary>
    private async Task<bool> Flush(CancellationToken cancel)
    {
        Entry[] entries;
        lock (_lock)
        {
            entries = [.. _entries];
        }

        // Keep the order of a user's entries, but let music and video as well
        // as other users go on when one of them is stuck.
        var stuck = new HashSet<(Guid, bool)>();
        foreach (var entry in entries)
        {
            var music = entry.Kind == "listen";
            if (stuck.Contains((entry.User, music)))
            {
                continue;
            }

            if (Wants(entry.User, music) && (!Connected(entry.User, music) || !await Deliver(entry, cancel).ConfigureAwait(false)))
            {
                stuck.Add((entry.User, music));
                continue;
            }

            lock (_lock)
            {
                _entries.Remove(entry);
                Save();
            }
        }

        return stuck.Count == 0;
    }

    /// <summary>Returns false when the entry should be sent again later.</summary>
    private async Task<bool> Deliver(Entry entry, CancellationToken cancel)
    {
        var account = Plugin.Instance.Find(entry.User)!;
        try
        {
            var status = entry switch
            {
                { Kind: "listen" } => await _diary.Music(account, "single", new() { ["listened_at"] = entry.At, ["track_metadata"] = entry.Body.DeepClone() }, cancel).ConfigureAwait(false),
                { Kind: "watch" } when DateTimeOffset.UtcNow.ToUnixTimeSeconds() - entry.At < RepeatWindow
                    => await _diary.Video(account, "/scrobble/stop", WithProgress(entry.Body, 100), cancel).ConfigureAwait(false),
                _ => await _diary.Video(account, "/sync/history", Metadata.Dated(entry.Body, DateTimeOffset.FromUnixTimeSeconds(entry.At)), cancel).ConfigureAwait(false),
            };
            if (status == HttpStatusCode.Conflict || (int)status is >= 200 and < 300)
            {
                return true;
            }

            if (status is HttpStatusCode.BadRequest or HttpStatusCode.RequestEntityTooLarge or HttpStatusCode.UnprocessableEntity)
            {
                _log.LogError("The diary refused an entry: {Body}", entry.Body.ToJsonString());
                return true;
            }

            _log.LogWarning("The diary answered {Status}. Trying again later.", (int)status);
        }
        catch (HttpRequestException e)
        {
            _log.LogWarning("Could not reach the diary, trying again later: {Reason}", e.Message);
        }

        return false;
    }

    private void Save()
    {
        Directory.CreateDirectory(Path.GetDirectoryName(_file)!);
        File.WriteAllText(_file + ".new", JsonSerializer.Serialize(_entries));
        File.Move(_file + ".new", _file, true);
    }
}
