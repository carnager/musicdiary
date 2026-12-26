using System.Net;
using System.Net.Http.Headers;
using System.Text;
using System.Text.Json.Nodes;

namespace MediaDiary;

/// <summary>Talks to the ListenBrainz and Trakt APIs of the diary.</summary>
public sealed class DiaryClient : IDisposable
{
    private const string ClientId = "Jellyfin";

    // A redirect would turn a POST into a GET, so it is reported instead.
    private readonly HttpClient _http = new(new SocketsHttpHandler
    {
        AllowAutoRedirect = false,
        PooledConnectionLifetime = TimeSpan.FromMinutes(5),
    })
    {
        Timeout = TimeSpan.FromSeconds(15),
        MaxResponseContentBufferSize = 1 << 20,
    };

    public DiaryClient() =>
        _http.DefaultRequestHeaders.UserAgent.Add(new("mediadiary-jellyfin", Plugin.Instance.Version.ToString(3)));

    public void Dispose() => _http.Dispose();

    public async Task<(HttpStatusCode Status, JsonNode? Body)> Send(HttpMethod method, string path, JsonNode? body, AuthenticationHeaderValue? auth, CancellationToken cancel)
    {
        if (Plugin.Instance.Configuration.Url.Length == 0)
        {
            throw new HttpRequestException("Save the address of your diary first.");
        }

        using var request = new HttpRequestMessage(method, Plugin.Instance.Configuration.Url + path);
        request.Headers.Authorization = auth;
        if (body is not null)
        {
            request.Content = new StringContent(body.ToJsonString(), Encoding.UTF8, "application/json");
        }

        try
        {
            using var response = await _http.SendAsync(request, cancel).ConfigureAwait(false);
            if (response.Headers.Location is { } target)
            {
                throw new HttpRequestException($"The diary redirects to {new Uri(request.RequestUri!, target).GetLeftPart(UriPartial.Authority)}. Use that address instead.");
            }

            var text = await response.Content.ReadAsStringAsync(cancel).ConfigureAwait(false);
            var json = response.Content.Headers.ContentType?.MediaType == "application/json" ? JsonNode.Parse(text) : null;
            return (response.StatusCode, json);
        }
        catch (OperationCanceledException e) when (!cancel.IsCancellationRequested)
        {
            throw new HttpRequestException("The diary did not answer in time.", e);
        }
        catch (System.Text.Json.JsonException e)
        {
            throw new HttpRequestException("The diary sent an unexpected answer.", e);
        }
    }

    /// <summary>Returns the diary user a music token belongs to, or null.</summary>
    public async Task<string?> CheckToken(string token, CancellationToken cancel)
    {
        var (status, body) = await Send(HttpMethod.Get, "/1/validate-token", null, new("Token", token), cancel).ConfigureAwait(false);
        if (status == HttpStatusCode.NotFound)
        {
            throw new HttpRequestException("There is no music diary at this address.");
        }

        return body?["valid"]?.GetValue<bool>() == true ? body["user_name"]?.GetValue<string>() : null;
    }

    public async Task<HttpStatusCode> Music(Account account, string type, JsonObject listen, CancellationToken cancel)
    {
        var body = new JsonObject { ["listen_type"] = type, ["payload"] = new JsonArray(listen) };
        return (await Send(HttpMethod.Post, "/1/submit-listens", body, new("Token", account.MusicToken), cancel).ConfigureAwait(false)).Status;
    }

    public async Task<HttpStatusCode> Video(Account account, string path, JsonObject body, CancellationToken cancel)
    {
        var fresh = account.Expires - DateTimeOffset.UtcNow.ToUnixTimeSeconds() > 86400;
        if (fresh)
        {
            var status = await Post(account).ConfigureAwait(false);
            if (status != HttpStatusCode.Unauthorized)
            {
                return status;
            }
        }

        return await Refresh(account, cancel).ConfigureAwait(false) is { } renewed
            ? await Post(renewed).ConfigureAwait(false)
            : HttpStatusCode.Unauthorized;

        async Task<HttpStatusCode> Post(Account a) =>
            (await Send(HttpMethod.Post, "/trakt" + path, body, new("Bearer", a.AccessToken), cancel).ConfigureAwait(false)).Status;
    }

    private async Task<Account?> Refresh(Account account, CancellationToken cancel)
    {
        var (status, tokens) = await Send(
            HttpMethod.Post,
            "/trakt/oauth/token",
            new JsonObject { ["client_id"] = ClientId, ["grant_type"] = "refresh_token", ["refresh_token"] = account.RefreshToken },
            null,
            cancel).ConfigureAwait(false);
        if (status is not (HttpStatusCode.OK or HttpStatusCode.Unauthorized))
        {
            throw new HttpRequestException($"The diary answered {(int)status} to a renewal.");
        }

        Plugin.Instance.Update(account.User, a =>
        {
            // Someone may have paired again in the meantime.
            if (a.RefreshToken == account.RefreshToken)
            {
                a.SetVideoTokens(status == HttpStatusCode.OK ? tokens : null);
            }
        });
        var renewed = Plugin.Instance.Find(account.User);
        return renewed?.AccessToken.Length > 0 ? renewed : null;
    }

    /// <summary>Asks for a code that the user enters in the diary.</summary>
    public async Task<JsonNode> RequestCode(CancellationToken cancel)
    {
        var (status, body) = await Send(HttpMethod.Post, "/trakt/oauth/device/code", new JsonObject { ["client_id"] = ClientId }, null, cancel).ConfigureAwait(false);
        return status == HttpStatusCode.OK && body is not null
            ? body
            : throw new HttpRequestException(status == HttpStatusCode.NotFound || status == HttpStatusCode.MethodNotAllowed
                ? "There is no movie and TV diary at this address."
                : $"The diary answered {(int)status}.");
    }

    /// <summary>Returns the tokens once the code was entered. Throws when it has expired.</summary>
    public async Task<JsonNode?> RedeemCode(string device, CancellationToken cancel)
    {
        var (status, body) = await Send(HttpMethod.Post, "/trakt/oauth/device/token", new JsonObject { ["client_id"] = ClientId, ["code"] = device }, null, cancel).ConfigureAwait(false);
        return status switch
        {
            HttpStatusCode.OK => body,
            HttpStatusCode.BadRequest => null,
            _ => throw new HttpRequestException("The code has expired. Try again."),
        };
    }
}
