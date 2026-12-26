using System.Collections.Concurrent;
using MediaBrowser.Common.Api;
using MediaBrowser.Controller.Library;
using Microsoft.AspNetCore.Authorization;
using Microsoft.AspNetCore.Mvc;

namespace MediaDiary;

/// <summary>
/// The settings page talks to this and not to the plugin configuration, so
/// credentials never reach the browser and saving can't undo a renewal.
/// </summary>
[ApiController]
[Route("MediaDiary")]
[Authorize(Policy = Policies.RequiresElevation)]
public class SettingsController(IUserManager users, DiaryClient diary, Outbox outbox) : ControllerBase
{
    private static readonly ConcurrentDictionary<Guid, string> _pairing = new();

    [HttpGet("Settings")]
    public object Get() => new
    {
        Plugin.Instance.Configuration.Url,
        Users = users.GetUsers().OrderBy(u => u.Username).Select(u =>
        {
            var a = Plugin.Instance.Find(u.Id) ?? new();
            return new
            {
                u.Id,
                Name = u.Username,
                a.Music,
                a.MusicName,
                a.Video,
                Paired = a.AccessToken.Length > 0,
                Waiting = outbox.Waiting(u.Id),
            };
        }),
    };

    [HttpPut("Settings")]
    public ActionResult SetUrl([FromBody] UrlRequest request)
    {
        var url = request.Url.Trim().TrimEnd('/');
        if (url.Length > 0 && (!Uri.TryCreate(url, UriKind.Absolute, out var parsed)
            || parsed.Scheme is not ("http" or "https") || parsed.Query.Length > 0 || parsed.UserInfo.Length > 0))
        {
            return Problem("Enter an address such as https://diary.example.com");
        }

        Plugin.Instance.SetUrl(url);
        outbox.Wake();
        return NoContent();
    }

    [HttpPut("Users/{user}")]
    public async Task<ActionResult> SetUser(Guid user, [FromBody] UserRequest request, CancellationToken cancel)
    {
        if (users.GetUserById(user) is null)
        {
            return NotFound();
        }

        string? name = null;
        var token = request.Token?.Trim();
        if (!string.IsNullOrEmpty(token))
        {
            try
            {
                name = await diary.CheckToken(token, cancel).ConfigureAwait(false);
            }
            catch (HttpRequestException e)
            {
                return Problem(e.Message);
            }

            if (name is null)
            {
                return Problem("The diary does not know this token.");
            }
        }

        Plugin.Instance.Update(user, a =>
        {
            a.Music = request.Music ?? a.Music;
            a.Video = request.Video ?? a.Video;
            if (name is not null)
            {
                (a.MusicToken, a.MusicName) = (token!, name);
            }
        });
        outbox.Wake();
        return NoContent();
    }

    [HttpPost("Users/{user}/Pair")]
    public async Task<ActionResult> Pair(Guid user, CancellationToken cancel)
    {
        if (users.GetUserById(user) is null)
        {
            return NotFound();
        }

        try
        {
            var code = await diary.RequestCode(cancel).ConfigureAwait(false);
            _pairing[user] = code["device_code"]!.GetValue<string>();
            return Ok(new { Code = code["user_code"]!.GetValue<string>(), Url = code["verification_url"]!.GetValue<string>() });
        }
        catch (HttpRequestException e)
        {
            return Problem(e.Message);
        }
    }

    [HttpGet("Users/{user}/Pair")]
    public async Task<ActionResult> CheckPair(Guid user, CancellationToken cancel)
    {
        if (!_pairing.TryGetValue(user, out var device))
        {
            return Problem("The code has expired. Try again.");
        }

        try
        {
            if (await diary.RedeemCode(device, cancel).ConfigureAwait(false) is not { } tokens)
            {
                return Ok(new { Paired = false });
            }

            _pairing.TryRemove(user, out _);
            Plugin.Instance.Update(user, a =>
            {
                a.Video = true;
                a.SetVideoTokens(tokens);
            });
            outbox.Wake();
            return Ok(new { Paired = true });
        }
        catch (HttpRequestException e)
        {
            return Problem(e.Message);
        }
    }

    /// <summary>Forgets the credentials for music or video.</summary>
    [HttpDelete("Users/{user}/{kind}")]
    public ActionResult Disconnect(Guid user, string kind)
    {
        Plugin.Instance.Update(user, a =>
        {
            if (kind == "Music")
            {
                (a.Music, a.MusicToken, a.MusicName) = (false, string.Empty, string.Empty);
            }
            else if (kind == "Video")
            {
                a.Video = false;
                a.SetVideoTokens(null);
            }
        });
        outbox.Wake();
        return NoContent();
    }

    private BadRequestObjectResult Problem(string message) => BadRequest(new { Message = message });

    public record UrlRequest(string Url);

    public record UserRequest(bool? Music, bool? Video, string? Token);
}
