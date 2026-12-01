// Generates UUID v4 identifiers that also work on an insecure origin.
//
// crypto.randomUUID() exists only in a secure context (HTTPS or localhost).
// crypto.getRandomValues() is available everywhere, so the fallback builds a
// version 4 UUID from it. Nothing here throws on an insecure origin.

const HEX = '0123456789abcdef';

// formatUuid writes 16 random bytes as a lowercase UUID v4 string,
// forcing the version (4) and variant (10xx) nibbles per RFC 4122.
function formatUuid(bytes: Uint8Array): string {
	bytes[6] = (bytes[6] & 0x0f) | 0x40;
	bytes[8] = (bytes[8] & 0x3f) | 0x80;

	let uuid = '';
	for (let i = 0; i < 16; i++) {
		if (i === 4 || i === 6 || i === 8 || i === 10) uuid += '-';
		uuid += HEX[bytes[i] >>> 4] + HEX[bytes[i] & 0x0f];
	}
	return uuid;
}

export function newId(): string {
	const cryptoApi = globalThis.crypto;

	if (typeof cryptoApi?.randomUUID === 'function') {
		return cryptoApi.randomUUID();
	}

	if (typeof cryptoApi?.getRandomValues !== 'function') {
		throw new Error(
			'Prohlížeč neposkytuje žádný zdroj náhodných čísel (crypto.randomUUID ani crypto.getRandomValues)'
		);
	}

	return formatUuid(cryptoApi.getRandomValues(new Uint8Array(16)));
}
