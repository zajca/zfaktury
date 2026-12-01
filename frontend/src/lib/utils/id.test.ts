import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { newId } from './id';

const UUID_V4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

type CryptoMethod = 'randomUUID' | 'getRandomValues';

const saved = new Map<CryptoMethod, PropertyDescriptor | undefined>();

function setCryptoMethod(name: CryptoMethod, value: unknown) {
	Object.defineProperty(globalThis.crypto, name, {
		value,
		configurable: true,
		writable: true
	});
}

beforeEach(() => {
	for (const name of ['randomUUID', 'getRandomValues'] as const) {
		saved.set(name, Object.getOwnPropertyDescriptor(globalThis.crypto, name));
	}
});

afterEach(() => {
	for (const name of ['randomUUID', 'getRandomValues'] as const) {
		const descriptor = saved.get(name);
		if (descriptor) {
			Object.defineProperty(globalThis.crypto, name, descriptor);
		} else {
			delete (globalThis.crypto as unknown as Record<string, unknown>)[name];
		}
	}
	saved.clear();
	vi.restoreAllMocks();
});

describe('newId', () => {
	it('uses crypto.randomUUID when it is available', () => {
		const uuid = '01234567-89ab-4cde-8f01-23456789abcd';
		const randomUUID = vi.fn(() => uuid);
		setCryptoMethod('randomUUID', randomUUID);

		expect(newId()).toBe(uuid);
		expect(randomUUID).toHaveBeenCalledTimes(1);
	});

	it('falls back to getRandomValues when randomUUID is missing', () => {
		setCryptoMethod('randomUUID', undefined);

		const first = newId();
		const second = newId();

		expect(first).toMatch(UUID_V4);
		expect(second).toMatch(UUID_V4);
		expect(first).not.toBe(second);
	});

	it('sets the version and variant bits of the fallback uuid', () => {
		setCryptoMethod('randomUUID', undefined);
		setCryptoMethod('getRandomValues', (bytes: Uint8Array) => {
			bytes.fill(0xff);
			return bytes;
		});

		expect(newId()).toBe('ffffffff-ffff-4fff-bfff-ffffffffffff');
	});

	it('clears the version and variant bits the fallback must not keep', () => {
		setCryptoMethod('randomUUID', undefined);
		setCryptoMethod('getRandomValues', (bytes: Uint8Array) => {
			bytes.fill(0x00);
			return bytes;
		});

		expect(newId()).toBe('00000000-0000-4000-8000-000000000000');
	});

	it('throws a clear error when no crypto randomness is available', () => {
		setCryptoMethod('randomUUID', undefined);
		setCryptoMethod('getRandomValues', undefined);

		expect(() => newId()).toThrow(/žádný zdroj náhodných čísel/);
	});
});
