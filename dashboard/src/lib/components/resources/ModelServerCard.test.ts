import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import ModelServerCard from './ModelServerCard.svelte';

const server = { apiVersion: 'kubemoot.ai/v1alpha1', kind: 'ModelServer', metadata: { name: 'vllm-rig1', namespace: 'kubemoot' }, spec: { type: 'vllm' }, status: { ready: true, phase: 'Ready', capacity: { loadedModels: [{ name: 'qwen3:14b' }] } } } as never;

describe('ModelServerCard accelerator', () => {
	it('shows the accelerator, its node and busy and memory bars', () => {
		const { container } = render(ModelServerCard, {
			server,
			accelerator: { node: 'rig1', label: 'RTX 4090 24GB', busy: { label: 'Busy', text: '', fraction: 0.3, level: 'normal' }, memory: { label: 'Memory', text: '1 GiB of 2 GiB', fraction: 0.5, level: 'normal' } }
		});
		expect(screen.getByTestId('server-accelerator').textContent).toContain('RTX 4090 24GB');
		expect(container.textContent).toContain('rig1');
		expect(container.querySelectorAll('[role="meter"]')).toHaveLength(2);
	});

	it('says the accelerator is not available and draws no bars when its node is offline', () => {
		const { container } = render(ModelServerCard, { server, accelerator: { node: 'rig3', label: 'RTX 4090 24GB', unavailable: 'Not available to Kubemoot: node offline' } });
		expect(container.textContent).toContain('Not available to Kubemoot: node offline');
		expect(container.querySelector('[role="meter"]')).toBeNull();
	});

	it('shows no accelerator lines when the page could not tell', () => {
		render(ModelServerCard, { server });
		expect(screen.queryByTestId('server-accelerator')).toBeNull();
	});
});

const withStatus = (status: object) => ({ ...(server as object), status }) as never;

describe('ModelServerCard state and health', () => {
	it('shows an Unavailable server calmly, with what is missing and no health figures', () => {
		const unavailable = withStatus({ ready: false, phase: 'Unavailable', message: 'Service vllm/rig1 has no ready endpoints; pod rig1-0 is Pending' });
		const { container } = render(ModelServerCard, { server: unavailable });
		expect(container.textContent).toContain('Unavailable');
		expect(screen.getByTestId('server-message').textContent).toContain('pod rig1-0 is Pending');
		expect(screen.queryByTestId('server-health')).toBeNull();
		// The neutral badge, not the error one.
		expect(container.querySelector('.badge.unknown')).not.toBeNull();
		expect(container.querySelector('.badge.error')).toBeNull();
	});

	it('shows the engine figures of a ready server', () => {
		const ready = withStatus({ ready: true, phase: 'Ready', health: { requestsRunning: 3, requestsWaiting: 1, kvCacheUsagePercent: 25, generationTokensPerSecond: 40, observedAt: new Date().toISOString() } });
		render(ModelServerCard, { server: ready });
		const text = screen.getAllByTestId('server-health').map((r) => r.textContent ?? '').join(' | ');
		expect(text).toContain('3 running, 1 waiting');
		expect(text).toContain('25% in use');
		expect(text).toContain('40 tokens/s');
		expect(screen.queryByTestId('server-message')).toBeNull();
	});

	it('says since when the health is unknown and does not call the server failed', () => {
		const unknown = withStatus({ ready: true, phase: 'Ready', health: { unknownSince: new Date(Date.now() - 120_000).toISOString() } });
		const { container } = render(ModelServerCard, { server: unknown });
		expect(screen.getByTestId('server-health-note').textContent).toBe('Health unknown since 2 min ago');
		expect(container.textContent).not.toContain('Failed');
	});

	it('says plainly that Ollama reports no figures', () => {
		const ollama = withStatus({ ready: true, phase: 'Ready', health: { message: "Ollama's API reports no request counts, cache use or generation speed" } });
		render(ModelServerCard, { server: ollama });
		expect(screen.getByTestId('server-health-note').textContent).toContain('reports no request counts');
	});
});
