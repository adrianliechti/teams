// Page world, Teams top frame only. Observe the result of existing service
// requests. Never read headers, bodies, cookie values or WebSocket messages.
(() => {
    if (location.protocol !== 'https:' || location.port || !__TEAMS_HOSTS__.includes(location.hostname)) return;

    const emit = detail => document.dispatchEvent(new CustomEvent('teams:health', {detail}));
    const host = value => {
        try {
            const url = new URL(value, location.href);
            if (!['https:', 'wss:'].includes(url.protocol) || url.port) return '';
            return url.hostname.replace(/\.(?:rs-)?mcas(?:\.ms|-gov\.(?:ms|us))$/, '');
        } catch {
            return '';
        }
    };
    const service = name => /(^|\.)(teams\.microsoft\.com|teams\.cloud\.microsoft|trouter\.skype\.com|msg\.skype\.com)$/.test(name)
        || /(^|-)(teams-microsoft-com|teams-cloud-microsoft|trouter-skype-com|msg-skype-com)$/.test(name);
    const report = (status, url) => {
        const target = host(url);
        if (/^(login\.microsoftonline\.com|login\.microsoft\.com|login\.windows\.net|login-microsoftonline-com)$/.test(target)) {
            emit('rejected');
        } else if (service(target)) {
            if (status === 401) emit('rejected');
            else if (status === 403) emit('denied');
            else if (status >= 200 && status < 300) emit('ok');
        }
    };

    // Preserve the original promises, responses and exceptions. Keep the
    // observer off the sign-in page, including sign-in inside a popup.
    if (typeof fetch === 'function') {
        window.fetch = new Proxy(fetch, {
            apply(target, receiver, args) {
                const result = Reflect.apply(target, receiver, args);
                const input = args[0];
                if (service(host(input instanceof Request ? input.url : input))) {
                    result.then(response => report(response.status, response.url), error => {
                        if (error?.name !== 'AbortError') emit('failed');
                    });
                }
                return result;
            }
        });
    }
    if (typeof XMLHttpRequest === 'function') {
        const proto = XMLHttpRequest.prototype;
        proto.open = new Proxy(proto.open, {
            apply(target, receiver, args) {
                const result = Reflect.apply(target, receiver, args);
                if (service(host(args[1]))) {
                    const onError = () => emit('failed');
                    receiver.addEventListener('error', onError, {once: true});
                    receiver.addEventListener('loadend', () => {
                        receiver.removeEventListener('error', onError);
                        if (receiver.status) report(receiver.status, receiver.responseURL);
                    }, {once: true});
                }
                return result;
            }
        });
    }
    if (typeof WebSocket === 'function') {
        window.WebSocket = new Proxy(WebSocket, {
            construct(target, args, constructor) {
                const socket = Reflect.construct(target, args, constructor);
                if (service(host(socket.url))) {
                    let last = -Infinity;
                    socket.addEventListener('open', () => emit('opened'), {once: true});
                    // A yes/no indication of incoming traffic is sufficient.
                    // Do not inspect the event or change any socket settings.
                    socket.addEventListener('message', () => {
                        const now = performance.now();
                        if (now - last >= 1000) {
                            last = now;
                            emit('live');
                        }
                    });
                    socket.addEventListener('close', event => {
                        if (event.code !== 1000 && event.code !== 1001) emit('dropped');
                    }, {once: true});
                }
                return socket;
            }
        });
    }
})();
