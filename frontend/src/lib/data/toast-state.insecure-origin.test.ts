import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { toasts, toastSuccess, clearAllToasts } from './toast-state.svelte';

const UUID_V4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

let savedRandomUUID: PropertyDescriptor | undefined;

beforeEach(() => {
	savedRandomUUID = Object.getOwnPropertyDescriptor(globalThis.crypto, 'randomUUID');
	clearAllToasts();
});

afterEach(() => {
	if (savedRandomUUID) {
		Object.defineProperty(globalThis.crypto, 'randomUUID', savedRandomUUID);
	} else {
		delete (globalThis.crypto as unknown as Record<string, unknown>).randomUUID;
	}
	clearAllToasts();
	vi.restoreAllMocks();
});

describe('toast-state on an insecure origin', () => {
	it('adds a toast with a uuid v4 id when crypto.randomUUID is missing', () => {
		Object.defineProperty(globalThis.crypto, 'randomUUID', {
			value: undefined,
			configurable: true,
			writable: true
		});

		expect(() => toastSuccess('x')).not.toThrow();
		expect(toasts).toHaveLength(1);
		expect(toasts[0].id).toMatch(UUID_V4);
	});
});
