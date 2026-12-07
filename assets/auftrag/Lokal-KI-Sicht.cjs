'use strict';

// Sichtprüfung: öffnet eine HTML-Datei in Edge/Chrome ohne Fenster, macht Bildschirmfotos,
// sammelt Konsolenfehler und lässt ein bildfähiges Modell beschreiben, was zu sehen ist.

const { spawn } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');

const skippedFolders = new Set(['node_modules']);

function findBrowser() {
    const custom = process.env.LOKAL_KI_BROWSER;
    if (custom && fs.existsSync(custom)) return custom;
    const candidates = [];
    if (process.platform === 'win32') {
        const roots = [process.env['ProgramFiles(x86)'], process.env.ProgramFiles, process.env.LOCALAPPDATA].filter(Boolean);
        for (const root of roots) {
            candidates.push(path.join(root, 'Microsoft', 'Edge', 'Application', 'msedge.exe'));
            candidates.push(path.join(root, 'Google', 'Chrome', 'Application', 'chrome.exe'));
        }
    } else if (process.platform === 'darwin') {
        candidates.push('/Applications/Google Chrome.app/Contents/MacOS/Google Chrome');
        candidates.push('/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge');
    } else {
        candidates.push('/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser', '/usr/bin/microsoft-edge');
    }
    return candidates.find(file => fs.existsSync(file)) || null;
}

// Merkt sich Änderungszeit und Größe aller HTML-Dateien im Projekt (ohne versteckte Ordner).
function snapshotHtml(project) {
    const found = new Map();
    const walk = (dir, depth) => {
        if (depth > 6 || found.size > 5000) return;
        let entries;
        try { entries = fs.readdirSync(dir, { withFileTypes: true }); } catch { return; }
        for (const entry of entries) {
            if (entry.name.startsWith('.') || skippedFolders.has(entry.name)) continue;
            const full = path.join(dir, entry.name);
            if (entry.isDirectory()) walk(full, depth + 1);
            else if (entry.isFile() && /\.html?$/i.test(entry.name)) {
                try {
                    const stat = fs.statSync(full);
                    found.set(full, `${stat.mtimeMs}:${stat.size}`);
                } catch { /* Datei verschwunden */ }
            }
        }
    };
    walk(project, 0);
    return found;
}

function changedHtml(project, before) {
    const now = snapshotHtml(project);
    return [...now].filter(([file, stamp]) => before.get(file) !== stamp)
        .map(([file]) => file)
        .sort((a, b) => fs.statSync(b).mtimeMs - fs.statSync(a).mtimeMs);
}

function delay(ms, signal) {
    return new Promise((resolve, reject) => {
        if (signal?.aborted) return reject(signal.reason);
        const timer = setTimeout(done, ms);
        function done() {
            signal?.removeEventListener('abort', aborted);
            resolve();
        }
        function aborted() {
            clearTimeout(timer);
            reject(signal.reason);
        }
        signal?.addEventListener('abort', aborted, { once: true });
    });
}

function connect(url) {
    return new Promise((resolve, reject) => {
        const socket = new WebSocket(url);
        const pending = new Map();
        const listeners = [];
        let nextId = 0;
        const client = {
            send(method, params = {}, timeout = 30000) {
                return new Promise((ok, fail) => {
                    const id = ++nextId;
                    const timer = setTimeout(() => {
                        pending.delete(id);
                        fail(new Error(`Browser antwortet nicht (${method}).`));
                    }, timeout);
                    pending.set(id, {
                        ok: value => { clearTimeout(timer); ok(value); },
                        fail: error => { clearTimeout(timer); fail(error); }
                    });
                    socket.send(JSON.stringify({ id, method, params }));
                });
            },
            on(listener) { listeners.push(listener); },
            close() { try { socket.close(); } catch { /* schon zu */ } }
        };
        socket.addEventListener('open', () => resolve(client), { once: true });
        socket.addEventListener('error', () => reject(new Error('Verbindung zum Browser fehlgeschlagen.')), { once: true });
        socket.addEventListener('message', event => {
            let message;
            try { message = JSON.parse(event.data); } catch { return; }
            if (message.id && pending.has(message.id)) {
                const call = pending.get(message.id);
                pending.delete(message.id);
                if (message.error) call.fail(new Error(message.error.message));
                else call.ok(message.result);
            } else if (message.method) {
                for (const listener of listeners) listener(message);
            }
        });
        socket.addEventListener('close', () => {
            for (const call of pending.values()) call.fail(new Error('Browserverbindung getrennt.'));
            pending.clear();
        });
    });
}

function describeProblem(message) {
    const { method, params } = message;
    if (method === 'Runtime.exceptionThrown') {
        const details = params.exceptionDetails;
        const text = details.exception?.description?.split('\n')[0] || details.text;
        return `Unbehandelter Fehler: ${text} (Zeile ${details.lineNumber + 1})`;
    }
    if (method === 'Runtime.consoleAPICalled' && (params.type === 'error' || params.type === 'assert')) {
        const text = params.args.map(arg => arg.value ?? arg.description ?? '').join(' ');
        return `console.error: ${text}`;
    }
    if (method === 'Log.entryAdded' && params.entry.level === 'error') {
        return `${params.entry.text}${params.entry.url ? ` (${params.entry.url})` : ''}`;
    }
    return null;
}

async function capturePage(htmlFile, { browser, workDir, signal, times, width = 1280, height = 720 }) {
    if (typeof WebSocket !== 'function') throw new Error('Für die Sichtprüfung wird Node.js 22 oder neuer benötigt.');
    const profile = path.join(workDir, `browser-${Date.now()}`);
    fs.mkdirSync(profile, { recursive: true });
    const child = spawn(browser, [
        '--headless=new', '--remote-debugging-port=0', `--user-data-dir=${profile}`,
        '--no-first-run', '--no-default-browser-check', '--disable-extensions', '--mute-audio',
        '--hide-scrollbars', `--window-size=${width},${height}`, '--enable-unsafe-swiftshader', 'about:blank'
    ], { stdio: 'ignore', windowsHide: true });
    const exited = new Promise(resolve => child.once('exit', resolve));
    let startError = null;
    child.once('error', error => { startError = error; });
    let browserClient = null;
    let page = null;

    try {
        const portFile = path.join(profile, 'DevToolsActivePort');
        const waitUntil = Date.now() + 20000;
        let port = null;
        while (!port) {
            if (startError) throw new Error(`Browser konnte nicht gestartet werden: ${startError.message}`);
            if (child.exitCode !== null) throw new Error(`Browser wurde sofort beendet (Code ${child.exitCode}).`);
            if (Date.now() > waitUntil) throw new Error('Browser hat keinen Steuerungsport geöffnet.');
            try {
                const lines = fs.readFileSync(portFile, 'utf8').split(/\r?\n/);
                if (lines.length > 1 && /^\d+$/.test(lines[0])) port = lines[0];
            } catch { /* noch nicht da */ }
            if (!port) await delay(150, signal);
        }

        const base = `http://127.0.0.1:${port}`;
        const version = await (await fetch(`${base}/json/version`, { signal })).json();
        browserClient = await connect(version.webSocketDebuggerUrl);
        const targets = await (await fetch(`${base}/json/list`, { signal })).json();
        const target = targets.find(entry => entry.type === 'page');
        if (!target) throw new Error('Browser hat keine Seite geöffnet.');
        page = await connect(target.webSocketDebuggerUrl);

        const problems = [];
        let loaded;
        const loadFired = new Promise(resolve => { loaded = resolve; });
        page.on(message => {
            if (message.method === 'Page.loadEventFired') loaded();
            const problem = describeProblem(message);
            if (problem && !problems.includes(problem) && problems.length < 20) problems.push(problem);
        });
        await page.send('Page.enable');
        await page.send('Runtime.enable');
        await page.send('Log.enable');
        await page.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false });

        const navigation = await page.send('Page.navigate', { url: pathToFileURL(htmlFile).href });
        if (navigation.errorText) throw new Error(`Seite konnte nicht geöffnet werden: ${navigation.errorText}`);
        const loadTimer = new AbortController();
        const loadedInTime = await Promise.race([
            loadFired.then(() => true),
            delay(15000, AbortSignal.any([signal, loadTimer.signal])).then(() => false)
        ]);
        loadTimer.abort();
        signal.throwIfAborted();
        if (!loadedInTime) problems.push('Die Seite war nach 15 s noch nicht fertig geladen.');

        const started = Date.now();
        const shots = [];
        for (const at of times) {
            await delay(Math.max(0, started + at - Date.now()), signal);
            const { data } = await page.send('Page.captureScreenshot', { format: 'jpeg', quality: 80 });
            shots.push({ at, data });
        }
        return { shots, problems };
    } finally {
        page?.close();
        if (browserClient) {
            await browserClient.send('Browser.close', {}, 3000).catch(() => {});
            browserClient.close();
        }
        if (child.exitCode === null && child.signalCode === null) {
            const exitedInTime = await Promise.race([exited.then(() => true), delay(3000).then(() => false)]);
            if (!exitedInTime) {
                child.kill();
                await Promise.race([exited, delay(3000)]);
            }
        }
        try { fs.rmSync(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }); } catch { /* bleibt im Auftragsordner */ }
    }
}

function ollamaBase() {
    const host = process.env.OLLAMA_HOST || '127.0.0.1:11434';
    return /^https?:\/\//.test(host) ? host.replace(/\/+$/, '') : `http://${host}`;
}

async function describeShots(shots, { model, signal }) {
    const seconds = ms => `${(ms / 1000).toLocaleString('de-DE')} s`;
    // Bilder mit höchstens 0,4 s Abstand bilden eine Serie.
    const series = [];
    shots.forEach((shot, index) => {
        const last = series[series.length - 1];
        if (last && shot.at - shots[index - 1].at <= 400) last.push(index + 1);
        else series.push([index + 1]);
    });
    const seriesText = series.map(group => group.length > 1
        ? `Bild ${group[0]} bis ${group[group.length - 1]} (${group.map(n => seconds(shots[n - 1].at)).join(', ')})`
        : `Bild ${group[0]} (${seconds(shots[group[0] - 1].at)})`).join('; ');
    const prompt = `Du siehst ${shots.length} Bildschirmfotos derselben Webseite, aufgenommen nach dem Laden in kurzen Serien: ${seriesText}. ` +
        'Beschreibe sachlich und knapp, was zu sehen ist: Objekte, Formen, Farben, Größen, Positionen im Bild und was sich verändert. ' +
        'Bewegungsrichtungen gibst du nur innerhalb einer Serie an (dort liegen die Bilder dicht beieinander). Zwischen den Serien nennst du nur die Positionen, ohne daraus eine Richtung abzuleiten. ' +
        'Sag bei jedem Objekt, wonach es am ehesten aussieht. Nenne leere, schwarze oder offensichtlich fehlerhafte Bereiche. ' +
        'Beschreibe nur, was wirklich sichtbar ist.';
    const request = think => fetch(`${ollamaBase()}/api/chat`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
            model,
            stream: false,
            ...(think === undefined ? {} : { think }),
            messages: [{ role: 'user', content: prompt, images: shots.map(shot => shot.data) }],
            options: { temperature: 0.2, num_ctx: 16384 }
        }),
        signal: AbortSignal.any([signal, AbortSignal.timeout(300000)])
    });
    let response = await request(false);
    if (response.status === 400) {
        const detail = await response.text();
        if (!/think/i.test(detail)) throw new Error(`Ollama lehnte die Bildanfrage ab: ${detail.slice(0, 300)}`);
        response = await request(undefined);
    }
    if (!response.ok) throw new Error(`Ollama antwortete mit ${response.status}: ${(await response.text()).slice(0, 300)}`);
    const answer = await response.json();
    const text = answer.message?.content?.trim();
    if (!text) throw new Error('Das Bildmodell hat keine Beschreibung geliefert.');
    return text;
}

module.exports = { findBrowser, snapshotHtml, changedHtml, capturePage, describeShots };
