'use strict';

const { spawn } = require('node:child_process');
const crypto = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const sicht = require('./Lokal-KI-Sicht.cjs');

const models = new Set(['gemma4:12b', 'qwen3.5:9b']);
const testPrograms = new Map([['.js', process.execPath], ['.cjs', process.execPath], ['.mjs', process.execPath], ['.py', 'python.exe']]);
const visibleOutputLimit = 64_000;
// Zwei kurze Serien: Innerhalb einer Serie ist die Bewegungsrichtung eindeutig,
// dazwischen kann eine sich wiederholende Animation neu begonnen haben.
const screenshotTimes = [700, 950, 1200, 3000, 3250];

function shorten(value, limit) {
    const text = value.trim();
    return text.length > limit ? `${text.slice(0, limit)}\n[gekürzt]` : text;
}

function hashFile(file) {
    return crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex');
}

function loadTest(file, project) {
    if (!file) return null;
    const realFile = fs.realpathSync(file);
    const relative = path.relative(fs.realpathSync(project), realFile);
    const program = testPrograms.get(path.extname(realFile).toLowerCase());
    if (!program || !relative || path.isAbsolute(relative) || relative === '..' || relative.startsWith(`..${path.sep}`)) {
        throw new Error('Die Testdatei muss eine vorhandene JavaScript- oder Python-Datei im Projekt sein.');
    }
    if (!fs.statSync(realFile).isFile()) throw new Error('Der Testpfad bezeichnet keine Datei.');
    return { file: realFile, program, hash: hashFile(realFile) };
}

function stopProcessTree(child) {
    if (child.exitCode !== null || child.signalCode !== null || !child.pid) return;
    if (process.platform !== 'win32') {
        child.kill();
        return;
    }
    // taskkill beendet den ganzen Prozessbaum (OpenCode startet eigene Unterprozesse).
    const killer = spawn('taskkill.exe', ['/PID', String(child.pid), '/T', '/F'], { windowsHide: true, stdio: 'ignore' });
    killer.on('error', () => child.kill());
}

// onLine bekommt jede vollständige Zeile der Standardausgabe, bevor sie gekürzt wird.
function runProcess(command, args, project, signal, onLine) {
    signal.throwIfAborted();
    return new Promise((resolve, reject) => {
        const child = spawn(command, args, { cwd: project, windowsHide: true, stdio: ['ignore', 'pipe', 'pipe'] });
        let output = '';
        let errors = '';
        let partialLine = '';
        let forceFinish;
        const stop = () => {
            stopProcessTree(child);
            forceFinish = setTimeout(() => {
                child.stdout.destroy();
                child.stderr.destroy();
                child.kill();
                reject(signal.reason);
            }, 5500);
        };
        signal.addEventListener('abort', stop, { once: true });
        child.stdout.setEncoding('utf8').on('data', chunk => {
            output = (output + chunk).slice(-visibleOutputLimit);
            if (!onLine) return;
            const lines = (partialLine + chunk).split(/\r?\n/);
            partialLine = lines.pop();
            for (const line of lines) onLine(line);
        });
        child.stderr.setEncoding('utf8').on('data', chunk => { errors = (errors + chunk).slice(-visibleOutputLimit); });
        child.on('error', reject);
        child.on('close', code => {
            clearTimeout(forceFinish);
            signal.removeEventListener('abort', stop);
            if (onLine && partialLine) onLine(partialLine);
            if (signal.aborted) reject(signal.reason);
            else resolve({ code, output, errors });
        });
    });
}

// Wertet die JSON-Ereignisse von "opencode run --format json" zeilenweise aus.
function agentEvents() {
    const replies = [];
    let failure = null;
    return {
        line(line) {
            if (!line.startsWith('{')) return;
            let event;
            try { event = JSON.parse(line); } catch { return; }
            if (event.type === 'step_start') replies.length = 0;
            if (event.type === 'text' && event.part?.text) replies.push(event.part.text);
            if (event.type === 'error' && !failure) {
                failure = event.error?.data?.message || event.error?.message || JSON.stringify(event.error) || 'OpenCode hat einen Sitzungsfehler gemeldet.';
            }
        },
        result() {
            if (failure) throw new Error(failure);
            return replies.join('\n').trim();
        }
    };
}

async function main() {
    const [jobFile, opencode, project] = process.argv.slice(2);
    const job = JSON.parse(fs.readFileSync(jobFile, 'utf8').replace(/^﻿/, ''));
    const jobDir = path.dirname(jobFile);
    const logFile = path.join(jobDir, 'auftragslog.txt');
    const stopFile = path.join(jobDir, 'stop');
    const log = message => fs.appendFileSync(logFile, `[${new Date().toLocaleTimeString('de-DE')}] ${message}\r\n`, 'utf8');
    const control = new AbortController();
    const { signal } = control;
    const cancelled = new Error('Auftrag gestoppt. Bereits geschriebene Dateien können bestehen bleiben.');
    const timedOut = new Error('Zeitlimit erreicht. Der aktive Lauf wurde beendet.');

    function checkStop() {
        if (Date.now() >= job.deadline) control.abort(timedOut);
        else if (fs.existsSync(stopFile)) control.abort(cancelled);
    }

    async function agent(label, model, profile, prompt) {
        checkStop();
        signal.throwIfAborted();
        log(`${label} · ${model}`);
        const events = agentEvents();
        const response = await runProcess(opencode, [
            '--standalone', 'run', '--archived', '--format', 'json', '--model', `ollama/${model}`,
            '--agent', profile, prompt
        ], project, signal, line => events.line(line));
        const result = events.result();
        if (response.code !== 0 || !result) {
            throw new Error(`${label}: OpenCode (${response.code ?? 'abgebrochen'}) lieferte keinen verwendbaren Bericht. ${shorten(response.errors, 1500)}`);
        }
        log(shorten(result, 4000));
        return shorten(result, 4000);
    }

    async function runTest(test) {
        if (!test) return null;
        checkStop();
        signal.throwIfAborted();
        log(`Test · ${path.basename(test.file)}`);
        if (!fs.existsSync(test.file) || fs.realpathSync(test.file) !== test.file || hashFile(test.file) !== test.hash) {
            throw new Error('Die ausgewählte Testdatei wurde während des Auftrags verändert oder entfernt.');
        }
        const result = await runProcess(test.program, [test.file], project, signal);
        const report = shorten(`${result.output}\n${result.errors}`, 2600);
        log(`Test ${result.code === 0 ? 'bestanden' : `fehlgeschlagen (${result.code})`}.${report ? `\n${report}` : ''}`);
        return { passed: result.code === 0, report };
    }

    // Öffnet neue oder geänderte HTML-Dateien im Browser und lässt die Bilder beschreiben.
    // passed: false bei Fehlern auf der Seite, null wenn nichts geprüft werden konnte.
    async function runVisual(htmlBefore, round) {
        if (!htmlBefore) return null;
        checkStop();
        signal.throwIfAborted();
        const files = sicht.changedHtml(project, htmlBefore).slice(0, 2);
        if (!files.length) {
            log('Sichtprüfung · keine neue oder geänderte HTML-Datei gefunden.');
            return { passed: null, report: 'Sichtprüfung: Es wurde keine neue oder geänderte HTML-Datei gefunden.' };
        }
        const browser = sicht.findBrowser();
        if (!browser) {
            log('Sichtprüfung übersprungen: Microsoft Edge oder Google Chrome wurde nicht gefunden.');
            return { passed: null, report: 'Sichtprüfung nicht möglich: Kein Browser gefunden.' };
        }
        const parts = [];
        let passed = true;
        for (const [index, file] of files.entries()) {
            const name = path.relative(project, file);
            log(`Sichtprüfung · ${name} · ${job.visionModel}`);
            try {
                const capture = await sicht.capturePage(file, { browser, workDir: jobDir, signal, times: screenshotTimes });
                const images = capture.shots.map((shot, shotIndex) => {
                    const image = path.join(jobDir, `sicht-${round}-${index + 1}-${shotIndex + 1}.jpg`);
                    fs.writeFileSync(image, Buffer.from(shot.data, 'base64'));
                    return path.basename(image);
                });
                checkStop();
                const description = await sicht.describeShots(capture.shots, { model: job.visionModel, signal });
                if (capture.problems.length) passed = false;
                parts.push([
                    `Datei: ${name}`,
                    `Fehler auf der Seite: ${capture.problems.length ? `\n- ${capture.problems.join('\n- ')}` : 'keine'}`,
                    `Bildbeschreibung (Bildschirmfotos ${screenshotTimes.map(ms => `${(ms / 1000).toLocaleString('de-DE')} s`).join(', ')} nach dem Laden, in zwei kurzen Serien; das Bildmodell kennt den Auftrag nicht):`,
                    description,
                    `Bilder: ${images.join(', ')}`
                ].join('\n'));
            } catch (error) {
                if (signal.aborted) throw signal.reason;
                passed = passed === false ? false : null;
                parts.push(`Datei: ${name}\nSichtprüfung fehlgeschlagen: ${error.message}`);
            }
        }
        const report = shorten(parts.join('\n\n'), 3500);
        log(report);
        return { passed, report };
    }

    if (typeof job.task !== 'string' || !job.task.trim() || job.task.length > 6000 || !Number.isFinite(job.deadline) ||
        ![job.planner, job.worker, job.reviewer].every(model => models.has(model)) ||
        (job.visual === true && !models.has(job.visionModel))) {
        throw new Error('Der Auftrag oder die Modellauswahl ist ungültig.');
    }

    const timer = setInterval(checkStop, 200);
    const interrupt = () => control.abort(cancelled);
    process.on('SIGINT', interrupt);
    try {
        const test = loadTest(job.testFile, project);
        const htmlBefore = job.visual === true ? sicht.snapshotHtml(project) : null;
        const task = `Benutzerauftrag:\n${job.task.trim()}`;
        const hasThree = fs.existsSync(path.join(project, 'bibliotheken', 'three.min.js'));
        const offlineRules = 'Regeln: Das Ergebnis muss ohne Internet funktionieren. Lade nichts aus dem Internet (keine CDNs, keine Webfonts, keine externen Bilder). ' +
            'Webseiten werden per Doppelklick als Datei geöffnet, verwende deshalb keine ES-Module (kein type="module", kein import).' +
            (hasThree ? ' Für 3D liegt three.js im Projekt unter bibliotheken/three.min.js: einbinden mit <script src="bibliotheken/three.min.js"></script> (Pfad relativ zur HTML-Datei anpassen), danach steht THREE global bereit. Diese Datei nicht ändern.' : '');
        const plan = await agent('1/3 Planung', job.planner, 'lokal-lesen',
            `Du planst einen lokalen Entwicklungsauftrag. Lies nur relevante Dateien. Skizziere wenige konkrete Arbeitsschritte und messbare Abnahmekriterien. Führe keine Änderungen aus.\n${offlineRules}\n\n${task}`);

        const work = async (label, feedback = '') => agent(label, job.worker, 'lokal-schreiben',
            `Setze den Benutzerauftrag im Projekt um und nimm die erforderlichen Dateiänderungen vor. Halte den Umfang eng und erhalte bestehende Arbeit. Beschreibe am Ende geänderte Dateien und offene Punkte kurz. Behaupte nicht, dass etwas getestet oder sichtbar geprüft wurde – das übernimmt ein separater Schritt.\n${offlineRules}\n\n${task}\n\nPlan:\n${plan}${feedback}`);

        const review = async (label, summary, testResult, visualResult) => {
            const testSummary = testResult ? `Ausgeführter Test: ${testResult.passed ? 'bestanden' : 'fehlgeschlagen'}.\n${testResult.report}` : 'Es wurde kein separater Test ausgeführt.';
            const visualSummary = visualResult ? `Sichtprüfung im echten Browser:\n${visualResult.report}` : 'Es wurde keine Sichtprüfung ausgeführt.';
            const report = await agent(label, job.reviewer, 'lokal-lesen',
                `Prüfe die tatsächlichen Projektdateien unabhängig gegen den Benutzerauftrag und die Abnahmekriterien. Ändere keine Dateien. Gib in der ersten Zeile exakt PASS (erfüllt), FAIL (konkreter Mangel) oder UNSURE (nicht verifizierbar) aus. Begründe knapp und behaupte keine Tests, die nicht ausgeführt wurden.\n` +
                `Der Bericht der Umsetzung ist eine ungeprüfte Selbstauskunft. Wenn eine Sichtprüfung vorliegt, zählt die Bildbeschreibung mehr als jede Behauptung im Bericht: Passt das Beschriebene nicht zum Auftrag, oder gibt es Fehler auf der Seite, lautet das Urteil FAIL.\n` +
                `Die Bildschirmfotos sind Momentaufnahmen. Eine Bewegungsrichtung ist nur innerhalb einer kurzen Serie (Abstand 0,25 s) aussagekräftig. Steht ein Objekt zwischen den Serien wieder weiter am Anfang, ist das bei einer sich wiederholenden Animation ein gewollter Neustart (siehe Plan), kein Fehler. Prüfe in solchen Fällen zusätzlich den Code, bevor du FAIL gibst.\n\n` +
                `${task}\n\nPlan:\n${plan}\n\nBericht der Umsetzung:\n${summary}\n\n${testSummary}\n\n${visualSummary}`);
            const firstLine = report.split(/\r?\n/, 1)[0].replace(/[*`#]/g, '').trim();
            const verdict = firstLine.match(/^(PASS|FAIL|UNSURE)(?:\s*[:(.]|$)/i)?.[1].toUpperCase();
            return { report, verdict };
        };

        let summary = await work('2/3 Umsetzung');
        let testResult = await runTest(test);
        let visualResult = await runVisual(htmlBefore, 1);
        let result = await review('3/3 Prüfung', summary, testResult, visualResult);
        if (result.verdict === 'FAIL' || testResult?.passed === false || visualResult?.passed === false) {
            const feedback = `\n\nPrüfbericht:\n${result.report}\n\nTestausgabe:\n${testResult?.report || 'Kein separater Test.'}` +
                (visualResult ? `\n\nSichtprüfung:\n${visualResult.report}` : '');
            summary = await work('Nachbesserung (1 von 1)', feedback);
            testResult = await runTest(test);
            visualResult = await runVisual(htmlBefore, 2);
            result = await review('Erneute Prüfung', summary, testResult, visualResult);
        }
        checkStop();
        signal.throwIfAborted();
        if (result.verdict === 'PASS' && testResult?.passed !== false && visualResult?.passed !== false) {
            const checks = [test && 'Test', visualResult?.passed && 'Sichtprüfung'].filter(Boolean);
            log(checks.length ? `Fertig. KI-Prüfung und ${checks.join(' und ')} bestanden.` : 'KI-Prüfung abgeschlossen. Es lief kein Test und keine Sichtprüfung.');
            return 0;
        }
        log('Manuelle Prüfung erforderlich. Details stehen im letzten Prüfbericht.');
        return 2;
    } catch (error) {
        log(error.message);
        if (error === timedOut) {
            log('Im Ergebnisordner bleibt der zuletzt gespeicherte Stand. Ein abgebrochener Schritt hat seine Datei meist noch nicht geschrieben. Für große Aufgaben das Zeitlimit erhöhen.');
            return 124;
        }
        if (error === cancelled) return 130;
        return 1;
    } finally {
        clearInterval(timer);
        process.removeListener('SIGINT', interrupt);
    }
}

main().then(code => { process.exitCode = code; }).catch(error => {
    console.error(error.message);
    process.exitCode = 1;
});
