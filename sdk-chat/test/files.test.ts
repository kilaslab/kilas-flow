import { describe, expect, it } from 'vitest';

import { fileAllowed, formatBytes } from '../src/files.js';

const file = (name: string, type: string) => ({ name, type });

describe('fileAllowed', () => {
	it('allows everything when the list is empty or a wildcard', () => {
		expect(fileAllowed(file('a.exe', 'application/octet-stream'), '')).toBe(true);
		expect(fileAllowed(file('a.exe', 'application/octet-stream'), '*')).toBe(true);
		expect(fileAllowed(file('a.exe', 'application/octet-stream'), '*/*')).toBe(true);
	});

	it('matches exact types, type families and extensions, case-insensitively', () => {
		const accept = 'image/*, application/PDF, .CSV';
		expect(fileAllowed(file('photo.JPG', 'image/jpeg'), accept)).toBe(true);
		expect(fileAllowed(file('invoice.pdf', 'application/pdf'), accept)).toBe(true);
		expect(fileAllowed(file('report.csv', ''), accept)).toBe(true);
		expect(fileAllowed(file('notes.txt', 'text/plain'), accept)).toBe(false);
		expect(fileAllowed(file('archive.zip', 'application/zip'), accept)).toBe(false);
	});

	it('does not let a type family match a longer family name', () => {
		expect(fileAllowed(file('x', 'imagex/png'), 'image/*')).toBe(false);
	});
});

describe('formatBytes', () => {
	it('picks a unit and rounds for reading', () => {
		expect(formatBytes(512)).toBe('512 B');
		expect(formatBytes(1536)).toBe('1.5 KB');
		expect(formatBytes(10 * 1024 * 1024)).toBe('10 MB');
		expect(formatBytes(3 * 1024 ** 3)).toBe('3 GB');
	});
});
