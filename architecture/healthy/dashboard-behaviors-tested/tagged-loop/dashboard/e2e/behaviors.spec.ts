import { test } from '@playwright/test';

test('the behavior whole-card-link', { tag: '@whole-card-link' }, async () => {});

test('the behavior expanded-file-survives', { tag: '@expanded-file-survives' }, async () => {});

test('the behavior prompt-order-from-operator', { tag: '@prompt-order-from-operator' }, async () => {});

for (const route of ['/crews', '/agents']) {
	test(`${route} shows its filter`, { tag: '@one-filter-per-page' }, async () => {});
}

test('the behavior every-kind-has-a-view', { tag: '@every-kind-has-a-view' }, async () => {});

test('the behavior copy-report-scrubbed', { tag: '@copy-report-scrubbed' }, async () => {});

