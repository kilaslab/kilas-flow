// @vitest-environment jsdom

import { describe, expect, it } from 'vitest';

import { renderMarkdown } from '../src/markdown-dom.js';

function render(source: string): HTMLElement {
	const container = document.createElement('div');
	container.append(renderMarkdown(document, source));
	return container;
}

describe('renderMarkdown', () => {
	it('builds paragraphs, emphasis, code, lists, headings and quotes as elements', () => {
		const html = render('## Plan\n\nIs **bold** and *soft* with `code`.\n\n3. third\n4. fourth\n\n- a\n- b\n\n> quoted\n\n```js\nconst a = 1;\n```').innerHTML;
		expect(html).toBe(
			'<h3 data-level="2">Plan</h3>' +
				'<p>Is <strong>bold</strong> and <em>soft</em> with <code>code</code>.</p>' +
				'<ol start="3"><li>third</li><li>fourth</li></ol>' +
				'<ul><li>a</li><li>b</li></ul>' +
				'<blockquote>quoted</blockquote>' +
				'<pre><code data-language="js">const a = 1;</code></pre>'
		);
	});

	it('skips no heading level, whatever the reply starts at, and keeps the size it was written at', () => {
		const headings = [...render('## Plan\n\n#### Detail\n\n## Next').children].map((heading) => `${heading.tagName}${heading.getAttribute('data-level')}`);
		expect(headings).toEqual(['H32', 'H43', 'H32']);
	});

	it('keeps a line break inside a paragraph', () => {
		expect(render('one\ntwo').innerHTML).toBe('<p>one<br>two</p>');
	});

	it('opens safe links in a new tab without leaking the opener or the referrer', () => {
		const link = render('[docs](https://example.com/a?b=1) and [mail](mailto:help@example.com)').querySelectorAll('a');
		expect(link).toHaveLength(2);
		expect(link[0]!.getAttribute('href')).toBe('https://example.com/a?b=1');
		expect(link[0]!.target).toBe('_blank');
		expect(link[0]!.rel).toBe('noopener noreferrer nofollow');
		expect(link[1]!.getAttribute('href')).toBe('mailto:help@example.com');
	});

	it('refuses javascript:, data: and relative link targets, keeping their text', () => {
		const container = render('[x](javascript:alert(1)) [y](data:text/html,<b>hi</b>) [z](/admin) [w](JaVaScRiPt:alert(2))');
		expect(container.querySelector('a')).toBeNull();
		expect(container.textContent).toContain('[x](javascript:alert(1)');
		expect(container.textContent).toContain('[z](/admin)');
	});

	it('shows markup in a reply as text, never as elements', () => {
		const container = render('<img src=x onerror="alert(1)"> **<script>alert(2)</script>** `<b>`');
		expect(container.querySelector('img, script, b')).toBeNull();
		expect(container.textContent).toBe('<img src=x onerror="alert(1)"> <script>alert(2)</script> <b>');
	});

	it('keeps markup inside a code block as text', () => {
		const container = render('```html\n<iframe src="https://evil.example"></iframe>\n```');
		expect(container.querySelector('iframe')).toBeNull();
		expect(container.querySelector('code')!.textContent).toBe('<iframe src="https://evil.example"></iframe>');
	});
});
