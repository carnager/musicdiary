using System.Text.Json.Nodes;
using MediaBrowser.Common.Configuration;
using MediaBrowser.Common.Plugins;
using MediaBrowser.Controller;
using MediaBrowser.Controller.Events;
using MediaBrowser.Controller.Library;
using MediaBrowser.Controller.Plugins;
using MediaBrowser.Model.Plugins;
using MediaBrowser.Model.Serialization;
using Microsoft.Extensions.DependencyInjection;

namespace MediaDiary;

public class Plugin : BasePlugin<Settings>, IHasWebPages
{
    private readonly Lock _lock = new();

    public Plugin(IApplicationPaths paths, IXmlSerializer xml)
        : base(paths, xml) => Instance = this;

    public static Plugin Instance { get; private set; } = null!;

    public override string Name => "mediadiary";

    public override Guid Id => new("c1a49f76-d8cf-4995-906b-893853add4bc");

    public override string Description => "Logs music, movies and TV shows in your mediadiary.";

    public Account? Find(Guid user) => Configuration.Accounts.FirstOrDefault(a => a.User == user);

    /// <summary>Changes one account. Accounts are replaced and never edited, so readers need no lock.</summary>
    public void Update(Guid user, Action<Account> change)
    {
        lock (_lock)
        {
            var account = Find(user)?.Copy() ?? new Account { User = user };
            change(account);
            Configuration.Accounts = [.. Configuration.Accounts.Where(a => a.User != user), account];
            SaveConfiguration();
        }
    }

    public void SetUrl(string url)
    {
        lock (_lock)
        {
            Configuration.Url = url;
            SaveConfiguration();
        }
    }

    public IEnumerable<PluginPageInfo> GetPages() =>
    [
        new() { Name = "mediadiary", EmbeddedResourcePath = "MediaDiary.Web.settings.html" },
        new() { Name = "mediadiaryjs", EmbeddedResourcePath = "MediaDiary.Web.settings.js" },
    ];
}

public class Settings : BasePluginConfiguration
{
    public string Url { get; set; } = string.Empty;

    public Account[] Accounts { get; set; } = [];
}

/// <summary>What one Jellyfin user logs, and with which credentials.</summary>
public class Account
{
    public Guid User { get; set; }

    public bool Music { get; set; }

    public string MusicToken { get; set; } = string.Empty;

    /// <summary>The diary user the token belongs to.</summary>
    public string MusicName { get; set; } = string.Empty;

    public bool Video { get; set; }

    public string AccessToken { get; set; } = string.Empty;

    public string RefreshToken { get; set; } = string.Empty;

    /// <summary>When the access token ends, in Unix seconds.</summary>
    public long Expires { get; set; }

    public Account Copy() => (Account)MemberwiseClone();

    public void SetVideoTokens(JsonNode? tokens)
    {
        AccessToken = tokens?["access_token"]?.GetValue<string>() ?? string.Empty;
        RefreshToken = tokens?["refresh_token"]?.GetValue<string>() ?? string.Empty;
        Expires = tokens is null ? 0 : tokens["created_at"]!.GetValue<long>() + tokens["expires_in"]!.GetValue<long>();
    }
}

public class Services : IPluginServiceRegistrator
{
    public void RegisterServices(IServiceCollection services, IServerApplicationHost host)
    {
        services.AddSingleton<DiaryClient>();
        services.AddSingleton<Outbox>();
        services.AddSingleton<Tracker>();
        services.AddHostedService(p => p.GetRequiredService<Outbox>());
        // Stops before the outbox, so plays that end with the server are kept.
        services.AddHostedService(p => p.GetRequiredService<Tracker>());
        services.AddScoped<IEventConsumer<PlaybackStartEventArgs>, PlaybackEvents>();
        services.AddScoped<IEventConsumer<PlaybackProgressEventArgs>, PlaybackEvents>();
        services.AddScoped<IEventConsumer<PlaybackStopEventArgs>, PlaybackEvents>();
    }
}
