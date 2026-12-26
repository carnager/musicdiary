using System.Globalization;
using System.Text.Json.Nodes;
using MediaBrowser.Controller.Entities;
using MediaBrowser.Controller.Entities.Audio;
using MediaBrowser.Controller.Entities.Movies;
using MediaBrowser.Controller.Entities.TV;
using MediaBrowser.Model.Entities;

namespace MediaDiary;

/// <summary>Describes library items in the terms of the ListenBrainz and Trakt APIs.</summary>
internal static class Metadata
{
    public static bool IsMusic(BaseItem item) => item is Audio and not AudioBook && item.ExtraType is null;

    public static bool IsVideo(BaseItem item) => item is Movie or Episode && item.ExtraType is null;

    /// <summary>Returns null when the diary could not tell what was played.</summary>
    public static JsonObject? Of(BaseItem item) => item switch
    {
        Audio audio => OfTrack(audio),
        Movie => new() { ["movie"] = OfItem(item) },
        Episode episode => OfEpisode(episode),
        _ => null,
    };

    private static JsonObject? OfTrack(Audio audio)
    {
        var artists = audio.Artists.Count > 0 ? audio.Artists : audio.AlbumArtists;
        if (artists.Count == 0 || string.IsNullOrWhiteSpace(audio.Name))
        {
            return null;
        }

        var info = new JsonObject
        {
            ["media_player"] = "Jellyfin",
            ["submission_client"] = "Jellyfin",
            ["artist_names"] = new JsonArray([.. artists.Select(a => (JsonNode)a)]),
        };
        if (audio.RunTimeTicks is > 0 and var ticks)
        {
            info["duration_ms"] = ticks / TimeSpan.TicksPerMillisecond;
        }

        if (audio.IndexNumber is int number)
        {
            info["tracknumber"] = number;
        }

        Add("recording_mbid", MetadataProvider.MusicBrainzRecording);
        Add("track_mbid", MetadataProvider.MusicBrainzTrack);
        Add("release_mbid", MetadataProvider.MusicBrainzAlbum);
        Add("release_group_mbid", MetadataProvider.MusicBrainzReleaseGroup);
        // Jellyfin keeps one ID, which would be wrong for a group of artists.
        if (artists.Count == 1 && audio.GetProviderId(MetadataProvider.MusicBrainzArtist) is { Length: > 0 } artist)
        {
            info["artist_mbids"] = new JsonArray(artist);
        }

        var track = new JsonObject
        {
            ["artist_name"] = string.Join(", ", artists),
            ["track_name"] = audio.Name,
            ["additional_info"] = info,
        };
        if (!string.IsNullOrWhiteSpace(audio.Album))
        {
            track["release_name"] = audio.Album;
        }

        return track;

        void Add(string key, MetadataProvider provider)
        {
            if (audio.GetProviderId(provider) is { Length: > 0 } id)
            {
                info[key] = id;
            }
        }
    }

    private static JsonObject? OfEpisode(Episode episode)
    {
        var item = OfItem(episode);
        item.Remove("year");
        var show = episode.Series is { } series ? OfItem(series) : new() { ["title"] = episode.SeriesName, ["ids"] = new JsonObject() };
        var numbered = episode is { ParentIndexNumber: not null, IndexNumber: not null };
        if (numbered)
        {
            item["season"] = episode.ParentIndexNumber;
            item["number"] = episode.IndexNumber;
        }

        var known = item["ids"]!.AsObject().Count > 0;
        return known || (numbered && !string.IsNullOrWhiteSpace((string?)show["title"]))
            ? new() { ["show"] = show, ["episode"] = item }
            : null;
    }

    private static JsonObject OfItem(BaseItem item)
    {
        var ids = new JsonObject();
        if (item.GetProviderId(MetadataProvider.Imdb) is { } imdb && imdb.StartsWith("tt", StringComparison.Ordinal))
        {
            ids["imdb"] = imdb;
        }

        Add("tmdb", MetadataProvider.Tmdb);
        Add("tvdb", MetadataProvider.Tvdb);
        var result = new JsonObject { ["title"] = item.Name, ["ids"] = ids };
        if (item.ProductionYear is int year)
        {
            result["year"] = year;
        }

        return result;

        void Add(string key, MetadataProvider provider)
        {
            if (long.TryParse(item.GetProviderId(provider), NumberStyles.None, CultureInfo.InvariantCulture, out var id) && id > 0)
            {
                ids[key] = id;
            }
        }
    }

    /// <summary>The other episodes in a file that holds several.</summary>
    public static IEnumerable<JsonObject> Others(BaseItem item)
    {
        if (item is not Episode { ParentIndexNumber: int season, IndexNumber: int first, IndexNumberEnd: int last } episode
            || string.IsNullOrWhiteSpace(episode.SeriesName))
        {
            yield break;
        }

        for (var number = first + 1; number <= Math.Min(last, first + 20); number++)
        {
            yield return new()
            {
                ["show"] = Of(item)!["show"]!.DeepClone(),
                ["episode"] = new JsonObject { ["season"] = season, ["number"] = number, ["ids"] = new JsonObject() },
            };
        }
    }

    /// <summary>A watch with its date, for the Trakt history API.</summary>
    public static JsonObject Dated(JsonObject media, DateTimeOffset at)
    {
        var date = at.UtcDateTime.ToString("yyyy-MM-ddTHH:mm:ssZ", CultureInfo.InvariantCulture);
        var item = (media["movie"] ?? media["episode"])!.DeepClone().AsObject();
        item["watched_at"] = date;
        if (media["movie"] is not null)
        {
            return new() { ["movies"] = new JsonArray(item) };
        }

        if (item["number"] is null)
        {
            return new() { ["episodes"] = new JsonArray(item) };
        }

        var show = media["show"]!.DeepClone().AsObject();
        var season = item["season"]!.GetValue<int>();
        show["seasons"] = new JsonArray(new JsonObject { ["number"] = season, ["episodes"] = new JsonArray(item) });
        return new() { ["shows"] = new JsonArray(show) };
    }
}
