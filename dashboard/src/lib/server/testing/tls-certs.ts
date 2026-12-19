// Test helper: a CA and a localhost serving certificate it signs, made with openssl.
import { execFileSync } from 'node:child_process';
import { existsSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const CA_CONFIG = 'ca.cnf';
const HOUR_MS = 3_600_000;
const DAY_MS = 24 * HOUR_MS;

type Run = (...args: string[]) => Buffer;

function openssl(dir: string): Run {
	return (...args: string[]) =>
		execFileSync('/usr/bin/openssl', args, { cwd: dir, stdio: 'pipe' });
}

/** A time in the form `openssl ca` takes: YYYYMMDDHHMMSSZ. */
function stamp(at: Date): string {
	return at
		.toISOString()
		.replaceAll(/[-:T]/g, '')
		.replace(/\.\d+Z$/, 'Z');
}

/**
* A period that began an hour ago and lasts two days. A certificate that began this second is 'not yet valid' to a
* clock that steps back by a second, and the WSL clock is corrected in steps.
*/
function currentPeriod(): { start: string; end: string } {
	const now = Date.now();
	return {
		start: stamp(new Date(now - HOUR_MS)),
		end: stamp(new Date(now + 2 * DAY_MS)),
	};
}

/** Writes the minimal `openssl ca` configuration once per directory; every certificate here is signed through it. */
function ensureCaConfig(dir: string) {
	if (existsSync(join(dir, CA_CONFIG))) return;
	writeFileSync(
		join(dir, CA_CONFIG),
		'[ca]\ndefault_ca=d\n[d]\ndatabase=index.txt\nnew_certs_dir=.\nserial=serial.txt\ndefault_md=sha256\npolicy=p\nunique_subject=no\n[p]\ncommonName=supplied\n',
	);
	writeFileSync(join(dir, 'index.txt'), '');
	writeFileSync(join(dir, 'serial.txt'), '0A\n');
}

/** Makes a new EC key and a certificate request for `subject`. */
function request(run: Run, key: string, csr: string, subject: string) {
	run(
		'req',
		'-new',
		'-newkey',
		'ec',
		'-pkeyopt',
		'ec_paramgen_curve:prime256v1',
		'-nodes',
		'-keyout',
		key,
		'-out',
		csr,
		'-subj',
		subject,
	);
}

/** Signs `csr` into `out` for the period given: with the CA's key, or with its own key when `selfSign` is set. */
function sign(
	run: Run,
	ca: string,
	csr: string,
	out: string,
	ext: string,
	period: { start: string; end: string },
	selfSign = false,
) {
	const signer = selfSign ? ['-selfsign'] : ['-cert', `${ca}-ca.crt`];
	run(
		'ca',
		'-batch',
		'-config',
		CA_CONFIG,
		...signer,
		'-keyfile',
		`${ca}-ca.key`,
		'-in',
		csr,
		'-out',
		out,
		'-startdate',
		period.start,
		'-enddate',
		period.end,
		'-extfile',
		ext,
		'-notext',
	);
}

/** Makes a CA and a localhost serving certificate it signs, with openssl, in a temp directory. */
export function makeCerts(dir: string, name: string) {
	const run = openssl(dir);
	const period = currentPeriod();
	ensureCaConfig(dir);
	request(run, `${name}-ca.key`, `${name}-ca.csr`, `/CN=${name}-ca`);
	writeFileSync(
		join(dir, `${name}-ca.ext`),
		'basicConstraints=critical,CA:TRUE\nkeyUsage=critical,keyCertSign\nsubjectKeyIdentifier=hash\n',
	);
	sign(
		run,
		name,
		`${name}-ca.csr`,
		`${name}-ca.crt`,
		`${name}-ca.ext`,
		period,
		true,
	);
	request(run, `${name}.key`, `${name}.csr`, '/CN=localhost');
	writeFileSync(
		join(dir, `${name}.ext`),
		'subjectAltName=DNS:localhost,IP:127.0.0.1\nextendedKeyUsage=serverAuth\n',
	);
	sign(run, name, `${name}.csr`, `${name}.crt`, `${name}.ext`, period);
}

/** Signs the CSR makeCerts left for `name` with its CA, for a period that ended in the past; returns the file. */
export function makeExpiredLeaf(dir: string, name: string): string {
	const out = `${name}-expired.crt`;
	ensureCaConfig(dir);
	sign(openssl(dir), name, `${name}.csr`, out, `${name}.ext`, {
		start: '20200101000000Z',
		end: '20200102000000Z',
	});
	return join(dir, out);
}
