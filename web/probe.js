// WebKit's isolated client world. The page can signal a connection outcome,
// but it cannot call a launcher command. The native host polls this function.
(() => {
    const empty = () => ({ok: 0, rejected: 0, failed: 0, denied: 0, dropped: 0, opened: 0, live: false});
    let counts = empty();
    document.addEventListener('teams:health', ({detail}) => {
        if (typeof detail !== 'string' || !Object.hasOwn(counts, detail)) return;
        if (detail === 'opened' || detail === 'live') counts.dropped = 0;
        if (detail === 'live') counts.live = true;
        else counts[detail] = Math.min(counts[detail] + 1, 100);
    });

    const visible = node => node && !node.closest('[hidden], [aria-hidden="true"]')
        && node.checkVisibility({checkOpacity: true, checkVisibilityCSS: true});
    const find = (selector, root = document) => [...root.querySelectorAll(selector)].find(visible);
    const me = '[data-tid="me-control-avatar-trigger"], [data-tid="me-button"], [data-tid="me-control"], #me-control';
    const app = '#app-bar, #app-bar-wrapper, [data-tid="app-bar"], [data-tid="app-bar-wrapper"], [data-tid="title-bar"], [data-tid^="app-bar-"], [role="main"]';
    const call = '#hangup-button, [data-tid="hangup-button"], [data-tid="call-end"], [data-tid="calling-screen"], [data-tid="call-controls"], [data-tid="call-screen"], [data-tid="meeting-stage"]';
    const modal = 'dialog[open], [role="alertdialog"], [role="dialog"][aria-modal="true"]';
    const banners = [
        '[role="alert"]', '[role="alertdialog"]', '[role="status"]', '[role="dialog"] [role="heading"]',
        '[data-tid*="banner" i]', '[data-tid*="connection-status" i]', '[data-tid*="error-page" i]',
        '[data-tid="notification-bar"]', '.fui-MessageBar', '#error', '#errorText',
        '#errorDescription', '#service_exception_message', '#error-code', '#errorDescriptionContainer'
    ].join(',');
    const messages = '[data-tid*="message-body"], [data-tid*="chat-pane"], [data-tid="chat-list"], [data-tid*="message-renderer"], [data-tid*="message-thread"], [role="log"], [role="feed"], [contenteditable]';

    // Only preselect the optional preference on the English Teams monitoring
    // notice. Defender handles the cookie when the user chooses Continue.
    const noticeHost = location.protocol === 'https:' && !location.port &&
        /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.access\.mcas\.ms$/.test(location.hostname);
    let noticeHandled = false;
    if (noticeHost) {
        document.addEventListener('change', event => {
            if (event.target?.type === 'checkbox') noticeHandled = true;
        }, true);
    }

    const text = node => (node.innerText || '').trim().replace(/\s+/g, ' ');
    const has = (selector, value) => [...document.querySelectorAll(selector)].some(node =>
        visible(node) && node.childElementCount <= 4 && text(node) === value);

    // Defender answers a refused sign-in with HTTP 200 and a static page.
    // Its title is the only stable marker, and it has no form to protect.
    const defenderBlock = () => !document.querySelector('input:not([type="hidden"])') &&
        has('h1,h2,h3,div,p,span,[role="heading"]', 'Access to Microsoft Teams is blocked');

    function defenderNotice(preselect) {
        const boxes = [...document.querySelectorAll('input[type="checkbox"]')].filter(visible);
        if (boxes.length !== 1) return false;
        const box = boxes[0];
        const label = 'Hide this notification for all apps for one week';
        const labels = [...box.labels, box.parentElement, box.nextElementSibling].filter(Boolean);
        if (!labels.some(node => text(node) === label) && box.getAttribute('aria-label') !== label) return false;
        if (!has('h1,h2,h3,div,p,span,[role="heading"]', 'Access to Microsoft Teams is monitored') ||
            !has('a,button,span,div,[role="link"]', 'Continue to Microsoft Teams')) return false;
        if (preselect && !noticeHandled && !box.disabled) {
            noticeHandled = true;
            if (!box.checked) box.click();
        }
        return true;
    }

    function editing() {
        // Teams often focuses an empty composer when opening a chat.
        if (document.activeElement?.matches('input, [role="textbox"]:not([contenteditable]):not(textarea)')) return true;
        if (find('[data-tid*="attachment-preview"], [data-tid*="upload-progress"]')) return true;
        // Only test for the existence of a draft. Never retrieve its contents.
        for (const node of document.querySelectorAll('[contenteditable="true"], [contenteditable=""], [contenteditable="plaintext-only"], textarea')) {
            if (!visible(node)) continue;
            if (node.matches('textarea')) {
                if (node.textLength > 0) return true;
                continue;
            }
            const walker = document.createTreeWalker(node, NodeFilter.SHOW_TEXT);
            while (walker.nextNode()) {
                if (walker.currentNode.length > 0) return true;
            }
            if (node.querySelector('img, video, [data-mention-id]')) return true;
        }
        return false;
    }

    function presenceDown(profile) {
        if (!profile) return false;
        const badge = find('[data-tid*="presence" i], .fui-PresenceBadge, [data-presence], [role="status"]', profile);
        for (const node of [profile, badge]) {
            if (!node) continue;
            for (const key of ['data-presence', 'data-status', 'aria-label', 'title']) {
                const label = node.getAttribute(key) || '';
                if (/\b(offline|disconnected|not connected|nicht verbunden|hors ligne|déconnecté|disconnesso)\b/i.test(label)
                    && !/appear offline|offline erscheinen|appar[aîi]tre hors ligne/i.test(label)) return true;
            }
        }
        return false;
    }

    const policy = /\bAADSTS(?:5300[0-4]|530035|53010|53011|50187)\b|access (?:has been |is )?blocked (?:by|due to)|you can[’']t get there from here|zugriff (?:wurde |ist )?(?:durch .{1,40} )?(?:blockiert|gesperrt|verweigert)/i;
    const expired = /\bAADSTS(?:50058|50173|70008|700082|700084|70043|70046)\b|\b(?:login_required|interaction_required)\b|(?:session|sign.in|authentication|credentials?).{0,30}expired|sign (?:back )?in again|please sign back in|(?:erneut|wieder) anmelden|sitzung.{0,18}abgelaufen|session (?:a )?expir[ée]|vous reconnecter|sessione.{0,18}scaduta/i;
    const lost = /\byou(?: are|[’']re) (?:currently )?offline\b|\b(?:reconnecting|trying to (?:re)?connect|connection lost|connection (?:was |is )?(?:interrupted|disconnected)|no (?:internet|network) connection|not connected to teams)\b|(?:can[’']t|couldn[’']t|unable to|trouble|problem|having (?:a )?hard time).{0,26}(?:connect|sync)|(?:messages|chats).{0,20}(?:out of date|not up.to.date|not syncing)|(?:trouble|problem).{0,30}(?:your chats|your messages)|(?:refresh|reload).{0,22}(?:sync|reconnect)|(?:sie sind|du bist) (?:derzeit )?offline|verbindung.{0,30}(?:getrennt|unterbrochen|verloren|wird wiederhergestellt|nicht hergestellt)|(?:kein[e]?|probleme.{0,20}) (?:internet)?verbindung|probleme.{0,24}synchronis|(?:vous êtes|vous travaillez) hors ligne|reconnexion|connexion (?:interrompue|perdue)|connessione (?:persa|interrotta)|riconnessione/i;

    function hint(isTeams, signingIn) {
        if (isTeams && /\/unsupported-browser\/?$/i.test(location.pathname)) return 'unsupported';
        // OAuth results may be in a query or fragment. Only classify errors,
        // and never send the parameters or error descriptions to the app.
        let auth = '';
        for (const raw of [location.search, location.hash.slice(1)]) {
            if (!/(^|[?&])error=/.test(raw)) continue;
            const params = new URLSearchParams(raw);
            if (params.has('error')) auth += ' ' + params.get('error') + ' ' + (params.get('error_description') || '').slice(0, 256);
        }
        if (policy.test(auth)) return 'blocked';
        if (/\bAADSTS50196\b/i.test(auth)) return 'loop';
        if (expired.test(auth)) return 'expired';

        // Inspect only short system notices, never the conversation or body.
        const notices = [];
        for (const node of document.querySelectorAll(banners)) {
            if (!visible(node) || node.closest(messages) || node.querySelector(messages)) continue;
            if (node.childElementCount > 20) continue;
            const text = node.innerText?.trim();
            if (text && text.length < 1500) notices.push(text);
        }
        if (notices.some(text => policy.test(text))) return 'blocked';
        if (notices.some(text => /\bAADSTS50196\b/i.test(text))) return 'loop';
        if (notices.some(text => expired.test(text))) return 'expired';
        if (signingIn) return 'sign-in';
        if (find('[data-tid="offline-banner"], [data-tid="disconnected-banner"], [data-tid="reconnecting-banner"]')) return 'disconnected';
        if (notices.some(text => lost.test(text))) return 'disconnected';
        return '';
    }

    globalThis.teamsSample = (isTeams, preselect = false) => {
        const profile = isTeams && find(me);
        const ready = !!(profile || (isTeams && find(app)));
        const signingIn = !isTeams || !!find('input[type="password"], #i0116, #idSIButton9') ||
            (!ready && !!find('input[type="email"]'));
        const blocked = noticeHost && defenderBlock();
        const snapshot = {
            ...counts, online: navigator.onLine, ready,
            busy: (signingIn && !blocked) || !!find(call) || !!find(modal) || editing(),
            presenceDown: presenceDown(profile),
            hint: blocked ? 'restricted' : noticeHost && defenderNotice(preselect) ? 'notice' : hint(isTeams, signingIn)
        };
        counts = empty();
        return snapshot;
    };
})();
