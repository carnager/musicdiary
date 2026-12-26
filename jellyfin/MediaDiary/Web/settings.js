const send = async (type, path, body) => {
    const request = { type, url: ApiClient.getUrl('MediaDiary/' + path), dataType: type === 'GET' || path.endsWith('/Pair') ? 'json' : undefined };
    if (body) Object.assign(request, { data: JSON.stringify(body), contentType: 'application/json' });
    try {
        return await ApiClient.fetch(request);
    } catch (response) {
        const problem = await response.json?.().catch(() => null);
        throw new Error(problem?.Message || 'Jellyfin could not carry out the request.');
    }
};

const element = (tag, attributes = {}, ...children) => {
    // Jellyfin sets up its own elements when they join the page, and only
    // when they come from HTML. createElement would do it too early.
    const holder = document.createElement('div');
    holder.innerHTML = attributes.is ? `<${tag} is="${attributes.is}"></${tag}>` : `<${tag}></${tag}>`;
    const node = holder.firstChild;
    for (const [name, value] of Object.entries(attributes)) {
        if (name.startsWith('on')) node.addEventListener(name.slice(2), value);
        else if (value === true) node.setAttribute(name, '');
        else if (value !== false && value != null) node.setAttribute(name, value);
    }
    node.append(...children);
    return node;
};

const button = (label, onclick, extra = '') =>
    element('button', { is: 'emby-button', type: 'button', class: 'raised ' + extra, onclick }, element('span', {}, label));

const text = (...children) => element('div', { class: 'fieldDescription', style: 'margin:.3em 0 1em' }, ...children);

export default function (view) {
    let timer;
    const list = view.querySelector('.diaryUsers');

    const attempt = async (work) => {
        Dashboard.showLoadingMsg();
        try {
            await work();
        } catch (error) {
            Dashboard.alert(error.message);
        } finally {
            Dashboard.hideLoadingMsg();
        }
    };

    const load = async () => {
        clearInterval(timer);
        const settings = await send('GET', 'Settings');
        view.querySelector('#diaryUrl').value = settings.Url;
        list.replaceChildren(...(settings.Url ? settings.Users.map(card) : []));
    };

    const toggle = (label, checked, change) => element('div', { class: 'checkboxContainer', style: 'margin-bottom:.5em' }, element('label', {},
        element('input', { is: 'emby-checkbox', type: 'checkbox', checked, onchange: (e) => change(e.target.checked) }), element('span', {}, label)));

    function card(user) {
        const path = 'Users/' + user.Id;
        const save = (change) => attempt(async () => {
            await send('PUT', path, change);
            await load();
        });
        const disconnect = (kind) => button('Disconnect', () => attempt(async () => {
            await send('DELETE', path + '/' + kind);
            await load();
        }));

        const music = element('div', { style: 'margin-bottom:1.5em' });
        if (user.Music && user.MusicName) {
            music.append(text('Listens go to the diary of ' + user.MusicName + '.'), disconnect('Music'));
        } else if (user.Music) {
            const token = element('input', { is: 'emby-input', type: 'password', label: 'Music token', autocomplete: 'off', 'aria-label': 'Music token of ' + user.Name });
            music.append(element('form', { onsubmit: (e) => { e.preventDefault(); if (token.value.trim()) save({ Token: token.value }); } },
                element('div', { class: 'inputContainer' }, token, text('Create one in the diary under Music → Devices.')),
                element('button', { is: 'emby-button', type: 'submit', class: 'raised' }, element('span', {}, 'Connect'))));
        }

        const video = element('div', {});
        if (user.Video && user.Paired) {
            video.append(text('Connected. You can also revoke access in the diary under Movies & TV → Devices.'), disconnect('Video'));
        } else if (user.Video) {
            video.append(text('Not connected yet.'), button('Connect', () => attempt(async () => {
                const { Code, Url } = await send('POST', path + '/Pair');
                clearInterval(timer);
                video.replaceChildren(text('Sign in to the diary for this user and enter this code under Movies & TV → Devices:'),
                    element('div', { class: 'diaryCode', style: 'font-size:1.8em;letter-spacing:.1em;font-family:monospace;user-select:all' }, Code),
                    text(element('a', { is: 'emby-linkbutton', class: 'button-link', href: Url, target: '_blank', rel: 'noopener' }, Url)));
                timer = setInterval(async () => {
                    try {
                        if ((await send('GET', path + '/Pair')).Paired) await load();
                    } catch (error) {
                        clearInterval(timer);
                        await load();
                        Dashboard.alert(error.message);
                    }
                }, 5000);
            })));
        }

        return element('div', { class: 'verticalSection', 'data-user': user.Id, style: 'margin-top:2.5em' },
            element('h2', { class: 'sectionTitle' }, user.Name),
            toggle('Music', user.Music, (on) => save({ Music: on })), music,
            toggle('Movies & TV', user.Video, (on) => save({ Video: on })), video,
            user.Waiting ? text(user.Waiting + (user.Waiting === 1 ? ' entry waits' : ' entries wait') + ' until the diary can be reached.') : '');
    }

    view.querySelector('.diaryAddress').addEventListener('submit', (e) => {
        e.preventDefault();
        attempt(async () => {
            await send('PUT', 'Settings', { Url: view.querySelector('#diaryUrl').value });
            await load();
        });
    });
    view.addEventListener('viewshow', () => attempt(load));
    view.addEventListener('viewhide', () => clearInterval(timer));
}
