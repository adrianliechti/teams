'use strict';

const byId = id => document.getElementById(id);
const send = command => window.webkit.messageHandlers.launcher.postMessage(command);

window.addEventListener('shell:command', event => send(event.detail));
document.addEventListener('click', event => {
    const button = event.target.closest('button[data-action]');
    if (button) send(button.dataset.action);
});

const labels = {
    reconnect: 'Reconnect',
    reset: 'Sign in again…',
    repair: 'Clear cache and retry',
    browser: 'Open in browser',
    dismiss: 'Dismiss',
    automatic: 'Turn off auto-reconnect'
};

function action(id, command) {
    const button = byId(id);
    button.hidden = !command;
    button.dataset.action = command || '';
    button.textContent = labels[command] || '';
}

function message(view) {
    const canRetry = !view.retried && !view.manual && !view.busy;
    const paused = view.busy ? 'Automatic recovery is paused while you work or sign in.' : '';
    switch (view.status) {
        case 'opening':
            return ['info', view.retried ? 'Reconnecting' : 'Opening', view.retried ? 'Reconnecting to Teams' : 'Opening Teams'];
        case 'cleaning':
            return ['info', 'Cleaning up', 'Preparing a fresh session'];
        case 'signing-in':
            return ['info', 'Sign in', 'Continue sign-in'];
        case 'notice':
            return ['info', 'Defender notice', 'Review the access notice'];
        case 'running':
            return ['good', 'Teams open', ''];
        case 'offline':
            return ['neutral', 'Offline', 'Waiting for a network connection',
                'Teams will check again when your Mac is online. Your session is intact.'];
        case 'disconnected':
            return ['warn', 'Disconnected', 'Teams has stopped syncing',
                paused || (canRetry ? 'Teams will reconnect once if the connection stays down.' :
                    view.retried ? 'Still offline after reconnecting. You may need to sign in again.' : 'Reconnect to resume live updates.'),
                view.retried ? 'reset' : 'reconnect', canRetry ? 'automatic' : view.retried ? 'repair' : 'reset'];
        case 'expired':
            return ['warn', 'Sign-in needed', 'Teams needs to verify your session',
                paused || (canRetry ? 'Teams will reopen once to request a new session.' : 'Sign in again to restore updates.'),
                view.retried ? 'reset' : 'reconnect', canRetry ? 'automatic' : view.retried ? 'browser' : 'reset'];
        case 'uncertain':
            return ['warn', 'Check connection', 'Teams may be offline',
                'If updates have stopped, reconnect. Your status will stay as you set it.', 'reconnect', 'reset'];
        case 'quiet':
            return ['warn', 'Check updates', 'No live traffic seen for at least five minutes',
                'Teams may just be idle. If messages have stopped updating, reconnect.', 'reconnect', 'dismiss'];
        case 'blocked':
            return ['error', 'Access restricted', 'Microsoft denied access',
                'Check your organization’s requirements or use an approved browser.', 'browser'];
        case 'restricted':
            return ['warn', 'Access blocked', 'Defender blocked this sign-in',
                view.pending ? paused || 'This can happen when your daily sign-in renews. Teams will reopen once.' :
                    view.retried ? 'Still blocked after reopening. Sign in again, or ask your IT team.' :
                        'Reconnect to check again. If it stays blocked, ask your IT team.',
                view.retried ? 'reset' : 'reconnect', view.pending ? 'automatic' : view.retried ? 'reconnect' : 'browser'];
        case 'loop':
            return ['warn', 'Sign-in paused', 'Sign-in keeps redirecting',
                'Try a clean sign-in for this launcher. If it keeps happening, use your organization’s approved browser.', 'reset', 'browser'];
        case 'untrusted':
            return ['warn', 'Redirect stopped', 'A site outside Teams tried to open',
                view.stoppedHost ? 'Stopped a redirect to ' + view.stoppedHost : 'The redirect was stopped. You can start over in your usual browser.',
                view.layout === 'card' ? 'browser' : 'dismiss', 'reconnect'];
        case 'unsupported':
            return ['warn', 'Browser required', 'Teams needs a supported browser',
                'Open Teams in a browser approved by your organization. This launcher uses a separate session.', 'browser', 'reconnect'];
        case 'stalled':
            return ['warn', 'Slow response', 'Teams is taking longer than usual',
                'You can wait, reconnect, or clear cached files and try again.', 'reconnect', 'repair'];
        case 'unresponsive':
            return ['warn', 'Page frozen', 'Teams has stopped responding',
                'Reconnect opens a new page with your current session. Unsent changes may be lost.', 'reconnect'];
        case 'crashed':
            return ['error', 'Stopped', 'The Teams page closed unexpectedly',
                'Reconnect to open a new page with your existing sign-in.', 'reconnect', 'browser'];
        default:
            return ['error', 'Couldn’t load', 'Teams couldn’t load',
                'Check your internet connection or VPN, then reconnect. Your session is intact.', 'reconnect', 'browser'];
    }
}

window.render = view => {
    const [tone, status, title, detail, primary, secondary] = message(view);
    document.body.dataset.tone = tone;
    document.body.dataset.layout = view.layout;
    document.body.toggleAttribute('data-working', ['opening', 'cleaning'].includes(view.status));
    byId('status').textContent = status;
    byId('origin').hidden = !view.host;
    byId('host').textContent = view.host;
    byId('host').title = view.host;
    byId('managed').hidden = !view.proxy;
    byId('title').textContent = title;
    byId('detail').textContent = detail || '';
    action('primary', primary);
    action('secondary', secondary);
};
send('ready');
