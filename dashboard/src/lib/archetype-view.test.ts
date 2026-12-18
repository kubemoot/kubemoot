import { describe, expect, it } from 'vitest';
import type { ArchetypeSignal, Condition, Crew, Moot } from '#lib/types/kubemoot.js';
import { allowedCrewArchetypes, conditionBadge, conditionRows, crewArchetypeOf, crewsOnArchetype, filesByRole, mootArchetypeOf, mootsOnArchetype, settingsOf, signalFlags } from './archetype-view.js';

const cond = (type: string, status: Condition['status'], reason = '', message = ''): Condition => ({ type, status, reason, message, lastTransitionTime: '' });
const crew = (name: string, ns: string, archetype?: string, named?: string, conditions?: Condition[]): Crew => ({
	apiVersion: 'v1',
	kind: 'Crew',
	metadata: { name, namespace: ns },
	spec: named ? { archetype: { name: named } } : {},
	status: { archetype, conditions }
});
const moot = (name: string, archetype?: string): Moot => ({ apiVersion: 'v1', kind: 'Moot', metadata: { name }, status: { archetype } });

describe('crewArchetypeOf', () => {
	it('gives the archetype that applies, what the crew named and the operator message', () => {
		const c = crew('a', 'ns', 'panel', 'panel', [cond('ArchetypeResolved', 'True', 'ArchetypeNamed', 'spec.archetype names panel')]);
		expect(crewArchetypeOf(c)).toEqual({ name: 'panel', named: 'panel', status: 'True', reason: 'ArchetypeNamed', message: 'spec.archetype names panel' });
	});

	it('says the default applied when the crew names none, and shows the failure when the archetype is not installed', () => {
		const defaulted = crewArchetypeOf(crew('a', 'ns', 'panel', undefined, [cond('ArchetypeResolved', 'True', 'ArchetypeDefaulted', 'Name one.')]));
		expect(defaulted.named).toBeNull();
		expect(defaulted.reason).toBe('ArchetypeDefaulted');
		const missing = crewArchetypeOf(crew('a', 'ns', undefined, 'gone', [cond('ArchetypeResolved', 'False', 'ArchetypeNotFound', 'gone is not installed')]));
		expect(missing).toMatchObject({ name: null, named: 'gone', status: 'False', message: 'gone is not installed' });
	});

	it('reads a crew the operator has not reconciled', () => {
		expect(crewArchetypeOf({ apiVersion: 'v1', kind: 'Crew', metadata: { name: 'a' }, spec: {} })).toEqual({ name: null, named: null, status: null, reason: null, message: null });
	});
});

describe('mootArchetypeOf and allowedCrewArchetypes', () => {
	it('reads the Moot the same way', () => {
		const m: Moot = { ...moot('pilot', 'commons'), spec: { archetype: { name: 'commons' }, allowedCrewArchetypes: ['panel'] }, status: { archetype: 'commons', conditions: [cond('ArchetypeResolved', 'True', 'ArchetypeNamed', 'ok')] } };
		expect(mootArchetypeOf(m)).toMatchObject({ name: 'commons', named: 'commons', message: 'ok' });
		expect(allowedCrewArchetypes(m.spec)).toEqual(['panel']);
	});

	it('allows any with none listed, or a list of the wrong shape', () => {
		expect(allowedCrewArchetypes(undefined)).toEqual([]);
		expect(allowedCrewArchetypes({ allowedCrewArchetypes: 'panel' as unknown as string[] })).toEqual([]);
	});
});

describe('who uses an archetype', () => {
	it('lists the crews whose status.archetype names it, sorted', () => {
		const crews = [crew('b', 'z', 'panel'), crew('a', 'z', 'panel'), crew('c', 'y', 'other'), crew('d', 'y')];
		expect(crewsOnArchetype('panel', crews)).toEqual(['z/a', 'z/b']);
		expect(crewsOnArchetype('none', crews)).toEqual([]);
	});

	it('lists the Moots the same way', () => {
		expect(mootsOnArchetype('commons', [moot('b', 'commons'), moot('a', 'commons'), moot('c', 'x')])).toEqual(['a', 'b']);
	});
});

describe('signalFlags', () => {
	const s = (extra: Partial<ArchetypeSignal>): ArchetypeSignal => ({ name: 'x', ...extra });
	it('says final unless the signal declares it is not', () => {
		expect(signalFlags(s({}))).toEqual(['final']);
		expect(signalFlags(s({ terminal: false }))).toEqual(['not final']);
		expect(signalFlags(s({ terminal: true }))).toEqual(['final']);
	});

	it('adds addressed and recheck', () => {
		expect(signalFlags(s({ addressed: true, startsRecheck: true }))).toEqual(['final', 'addressed to an agent', 'starts a recheck']);
	});
});

describe('filesByRole', () => {
	it('puts the files of no role first, then the roles in name order, files sorted', () => {
		const groups = filesByRole({ files: [{ role: 'tooler', files: ['b.md', 'a.md'] }, { files: ['z.md'] }, { role: 'analyst', files: ['c.md'] }] });
		expect(groups).toEqual([
			{ role: null, files: ['z.md'] },
			{ role: 'analyst', files: ['c.md'] },
			{ role: 'tooler', files: ['a.md', 'b.md'] }
		]);
	});

	it('reads a status with no files', () => {
		expect(filesByRole(undefined)).toEqual([]);
		expect(filesByRole({ files: [{ role: 'x' }] })).toEqual([{ role: 'x', files: [] }]);
	});
});

describe('settingsOf', () => {
	it('lists the fields that are set', () => {
		expect(settingsOf({ convene: 'domain', order: '', when: undefined, maxRounds: 2, enabled: false })).toEqual([
			{ label: 'convene', value: 'domain' },
			{ label: 'maxRounds', value: '2' },
			{ label: 'enabled', value: 'false' }
		]);
		expect(settingsOf(undefined)).toEqual([]);
	});
});

describe('conditions', () => {
	it('lists each condition with reason and message, and none as an empty list', () => {
		expect(conditionRows([cond('SignalsDeclared', 'False', 'UndeclaredSignal', 'file x names y')])).toEqual([{ type: 'SignalsDeclared', status: 'False', reason: 'UndeclaredSignal', message: 'file x names y' }]);
		expect(conditionRows(undefined)).toEqual([]);
	});

	it.each([
		['True', 'success'],
		['False', 'error'],
		['Unknown', 'unknown']
	] as const)('shows %s as %s', (status, badge) => {
		expect(conditionBadge(status)).toBe(badge);
	});
});
