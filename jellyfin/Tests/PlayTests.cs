using System.Text.Json.Nodes;
using MediaBrowser.Controller.Entities;
using MediaBrowser.Controller.Entities.Audio;
using MediaBrowser.Controller.Entities.Movies;
using MediaBrowser.Controller.Entities.TV;
using MediaDiary;
using Xunit;

public class PlayTests
{
    private static readonly DateTime _start = new(2026, 1, 2, 20, 0, 0, DateTimeKind.Utc);

    private static DateTime At(double seconds) => _start.AddSeconds(seconds);

    private static TimeSpan Seconds(double n) => TimeSpan.FromSeconds(n);

    private static Play New(double runtime, double position = 0) =>
        new(Guid.NewGuid(), true, [], Seconds(runtime), _start, Seconds(position), false);

    [Fact]
    public void HalfATrackCounts()
    {
        var play = New(200);
        play.Move(At(99), Seconds(99), false);
        Assert.False(play.Listened);
        play.Move(At(100), Seconds(100), false);
        Assert.True(play.Listened);
    }

    [Fact]
    public void FourMinutesOfALongTrackCount()
    {
        var play = New(3600);
        play.Move(At(240), Seconds(240), false);
        Assert.True(play.Listened);
    }

    [Fact]
    public void SkippingAheadDoesNotCount()
    {
        var play = New(200);
        play.Move(At(10), Seconds(180), false);
        play.Move(At(30), null, true);
        Assert.Equal(Seconds(30), play.Played);
        Assert.False(play.Listened);
    }

    [Fact]
    public void SkippingBackKeepsTheTime()
    {
        var play = New(200);
        play.Move(At(60), Seconds(60), false);
        play.Move(At(70), Seconds(0), false);
        play.Move(At(100), Seconds(30), false);
        Assert.True(play.Listened);
    }

    [Fact]
    public void PausesDoNotCount()
    {
        var play = New(200);
        play.Move(At(50), Seconds(50), true);
        play.Move(At(500), Seconds(50), false);
        play.Move(At(549), Seconds(99), true);
        Assert.Equal(Seconds(99), play.Played);
        Assert.False(play.Listened);
    }

    [Fact]
    public void ASilentPlayerDoesNotCount()
    {
        var play = New(200);
        play.Move(At(20), Seconds(20), false);
        play.Move(At(600), Seconds(20), true);
        Assert.Equal(Seconds(20), play.Played);
    }

    [Fact]
    public void ResumedVideoCountsByPosition()
    {
        var play = New(1000, 700);
        play.Move(At(99), Seconds(799), false);
        Assert.False(play.Watched);
        play.Move(At(100), Seconds(800), false);
        Assert.True(play.Watched);
        Assert.Equal(80, play.Percent);
    }

    [Fact]
    public void NoPositionMeansTheEnd()
    {
        var play = New(1000);
        play.Move(At(1000), null, true);
        Assert.Equal(100, play.Percent);
    }

    [Fact]
    public void TracksKeepEveryArtist()
    {
        var track = new Audio { Name = "Song", Album = "Album", Artists = ["One", "Two"], RunTimeTicks = Seconds(90).Ticks };
        track.ProviderIds = new() { ["MusicBrainzArtist"] = "first", ["MusicBrainzRecording"] = "recording" };
        var sent = Metadata.Of(track)!;
        Assert.Equal("One, Two", (string?)sent["artist_name"]);
        Assert.Equal(2, sent["additional_info"]!["artist_names"]!.AsArray().Count);
        Assert.Equal("recording", (string?)sent["additional_info"]!["recording_mbid"]);
        Assert.Equal(90000, (long)sent["additional_info"]!["duration_ms"]!);
        Assert.Null(sent["additional_info"]!["artist_mbids"]);
        Assert.Null(Metadata.Of(new Audio { Name = "Unknown" }));
    }

    [Fact]
    public void WatchesGetADate()
    {
        var movie = new Movie { Name = "Film", ProductionYear = 1999, ProviderIds = new() { ["Imdb"] = "tt1", ["Tmdb"] = "2", ["Tvdb"] = "bad" } };
        var at = new DateTimeOffset(_start);
        Assert.True(JsonNode.DeepEquals(
            JsonNode.Parse("""{"movies":[{"title":"Film","year":1999,"ids":{"imdb":"tt1","tmdb":2},"watched_at":"2026-01-02T20:00:00Z"}]}"""),
            Metadata.Dated(Metadata.Of(movie)!, at)));
        var media = JsonNode.Parse("""{"show":{"title":"Show","ids":{}},"episode":{"season":2,"number":3,"ids":{}}}""")!.AsObject();
        Assert.True(JsonNode.DeepEquals(
            JsonNode.Parse("""{"shows":[{"title":"Show","ids":{},"seasons":[{"number":2,"episodes":[{"season":2,"number":3,"ids":{},"watched_at":"2026-01-02T20:00:00Z"}]}]}]}"""),
            Metadata.Dated(media, at)));
    }

    [Fact]
    public void OnlyMusicMoviesAndEpisodesAreLogged()
    {
        Assert.True(Metadata.IsMusic(new Audio()));
        Assert.False(Metadata.IsMusic(new AudioBook()));
        Assert.True(Metadata.IsVideo(new Movie()));
        Assert.True(Metadata.IsVideo(new Episode()));
        Assert.False(Metadata.IsVideo(new Movie { ExtraType = MediaBrowser.Model.Entities.ExtraType.Trailer }));
    }
}
