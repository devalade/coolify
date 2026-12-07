#!/usr/bin/env node
/**
 * Prints the e2e/api results of the PHP stack and the Go stack as one row per
 * spec, for the GitHub step summary of the E2E workflow.
 *
 *   node .github/scripts/e2e-stack-report.mjs --php php.json --go go.json [--filter api/]
 *
 * Each argument is the JSON report of one Playwright run. A report that the run
 * did not write is reported as "not run", so a stack that fails before its
 * first spec still shows up instead of disappearing.
 */
import fs from 'node:fs';
import path from 'node:path';

const options = { filter: 'api/' };
const argv = process.argv.slice(2);
for (let index = 0; index < argv.length; index += 2) {
    options[argv[index].replace(/^--/, '')] = argv[index + 1] ?? '';
}

const php = collect(options.php, options.filter);
const go = collect(options.go, options.filter);
const specs = [...new Set([...php.results.keys(), ...go.results.keys()])].sort();

const lines = ['## e2e/api results per spec', ''];

if (specs.length === 0) {
    lines.push(
        `Neither run reported a spec under \`${options.filter}\`. ` +
            'The setup project of a run fails before the API suite starts.',
    );
} else {
    lines.push(
        `**${specs.length} specs: PHP ${count(php, 'pass')}/${specs.length} passing, ` +
            `Go ${count(go, 'pass')}/${specs.length} passing.**`,
        '',
        'The Go column is the progress of the API port; it does not fail the job.',
        '',
        '| Spec | PHP | Go |',
        '| --- | --- | --- |',
    );

    for (const spec of specs) {
        lines.push(`| ${cell(spec)} | ${php.results.get(spec) ?? 'not run'} | ${go.results.get(spec) ?? 'not run'} |`);
    }
}

lines.push('', missing(php, 'PHP'), missing(go, 'Go'));

console.log(lines.join('\n'));

function readReport(file) {
    if (!file || !fs.existsSync(file)) {
        return null;
    }

    return JSON.parse(fs.readFileSync(file, 'utf8'));
}

function collect(file, filter) {
    const report = readReport(file);
    const results = new Map();
    if (report === null) {
        return { file, results };
    }

    const rootDir = report.config?.rootDir ?? process.cwd();
    const visit = (suite, titles, depth) => {
        const chain = depth === 0 ? titles : [...titles, suite.title].filter(Boolean);
        for (const spec of suite.specs ?? []) {
            const key = `${relative(spec.file ?? suite.file, rootDir)} :: ${[...chain, spec.title].join(' › ')}`;
            if (key.startsWith(filter)) {
                results.set(key, status(spec));
            }
        }
        for (const child of suite.suites ?? []) {
            visit(child, chain, depth + 1);
        }
    };
    for (const suite of report.suites ?? []) {
        visit(suite, [], 0);
    }

    return { file, results };
}

function relative(file, rootDir) {
    if (!file) {
        return '';
    }
    const normalized = path.isAbsolute(file) ? path.relative(rootDir, file) : file;

    return normalized.split(path.sep).join('/');
}

function status(spec) {
    const tests = spec.tests ?? [];
    if (tests.length > 0 && tests.every((test) => test.status === 'skipped')) {
        return 'skip';
    }

    return spec.ok ? 'pass' : 'fail';
}

function count(report, state) {
    return [...report.results.values()].filter((value) => value === state).length;
}

function cell(spec) {
    return spec.replaceAll('|', '\\|');
}

function missing(report, name) {
    if (report.file && report.results.size === 0) {
        return `${name} has no result: \`${report.file}\` is missing, or the run stopped before the ${options.filter} suite.`;
    }

    return `${name}: ${report.results.size} specs.`;
}
