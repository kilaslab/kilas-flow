// Two code themes in the product's own code colours (web/src/app.css), so a
// snippet here and a Code node in the editor read the same.
const theme = (name, type, c) => ({
	name,
	type,
	colors: { 'editor.background': c.background, 'editor.foreground': c.text },
	tokenColors: [
		{ settings: { background: c.background, foreground: c.text } },
		{ scope: ['comment', 'punctuation.definition.comment'], settings: { foreground: c.comment } },
		{
			scope: ['keyword', 'storage', 'constant.language', 'variable.language', 'keyword.operator.new', 'punctuation.definition.heredoc'],
			settings: { foreground: c.keyword },
		},
		{ scope: ['keyword.operator', 'punctuation', 'meta.brace'], settings: { foreground: c.text } },
		{ scope: ['string', 'punctuation.definition.string', 'markup.inline.raw'], settings: { foreground: c.string } },
		{ scope: ['constant.numeric', 'constant.character.escape', 'constant.other'], settings: { foreground: c.number } },
		{ scope: ['entity.name.function', 'support.function', 'meta.function-call entity.name'], settings: { foreground: c.function } },
		{ scope: ['entity.name.type', 'entity.name.class', 'support.type', 'support.class', 'entity.name.tag'], settings: { foreground: c.type } },
		{
			scope: ['support.type.property-name', 'meta.object-literal.key', 'entity.name.tag.yaml', 'entity.other.attribute-name', 'variable.other.assignment.shell'],
			settings: { foreground: c.type },
		},
	],
});

export const light = theme('kilasflow-light', 'light', {
	background: '#f9fafb',
	text: '#12181c',
	keyword: '#753ba8',
	string: '#1c6d26',
	number: '#a34d00',
	comment: '#636a6f',
	function: '#005ca5',
	type: '#006b71',
});

export const dark = theme('kilasflow-dark', 'dark', {
	background: '#14181a',
	text: '#e5e8eb',
	keyword: '#c49bf3',
	string: '#94d186',
	number: '#fba962',
	comment: '#8b9499',
	function: '#64c4f0',
	type: '#67d2cc',
});
