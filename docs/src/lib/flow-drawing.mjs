// Where everything goes in the drawing of a workflow: the same shapes and the
// same positions as on the editor's canvas, worked out from the document alone.
// Only the ports that something is connected to are there.
import looks from './node-looks.json';

const TILE = 68;
const ROUND = 48;
const HUB = 56;
const PITCH = 24;

const portNames = { model: 'Model', tools: 'Tools', memory: 'Memory', outputParser: 'Parser', embedding: 'Embedding', true: 'true', false: 'false' };

/** What a node looks like, from src/lib/node-looks.json. */
export function lookOf(type) {
	const look = looks[type];
	if (!look) throw new Error(`docs/src/lib/node-looks.json has no entry for ${type}. Add its label, accent and icon, which are in web/src/lib/workflow-editor.`);
	return look;
}

/** A name in lines of about 19 letters, three at most. */
function lines(name) {
	const all = [];
	for (const word of name.split(' ')) {
		const last = all.at(-1);
		if (last && last.length + word.length < 19) all[all.length - 1] = `${last} ${word}`;
		else all.push(word);
	}
	return all.length > 3 ? [...all.slice(0, 2), `${all[2]}…`] : all;
}

function curve(sx, sy, tx, ty, upwards) {
	const reach = (distance) => (distance >= 0 ? 0.5 * distance : 6.25 * Math.sqrt(-distance));
	if (upwards) {
		const k = reach(sy - ty);
		return `M${sx} ${sy}C${sx} ${sy - k} ${tx} ${ty + k} ${tx} ${ty}`;
	}
	const k = reach(tx - sx);
	return `M${sx} ${sy}C${sx + k} ${sy} ${tx - k} ${ty} ${tx} ${ty}`;
}

/** A wire that goes back to an earlier step runs under the steps between. */
function wire(sx, sy, tx, ty) {
	if (tx - sx >= 40) return { d: curve(sx, sy, tx, ty), low: 0 };
	const out = sx + 24;
	const into = tx - 24;
	const y = Math.max(sy, ty) + 110;
	const r = 12;
	return { d: `M${sx} ${sy}H${out - r}Q${out} ${sy} ${out} ${sy + r}V${y - r}Q${out} ${y} ${out - r} ${y}H${into + r}Q${into} ${y} ${into} ${y - r}V${ty + r}Q${into} ${ty} ${into + r} ${ty}H${tx}`, low: y + 2 };
}

/**
 * @param {{ nodes: any[], connections: any[] }} workflow
 * @param {{ small?: boolean }} options small leaves out every word, for a card
 */
export function drawFlow(workflow, { small = false } = {}) {
	const steps = workflow.nodes.filter((node) => node.type !== 'kilasflow.stickyNote');
	const isMain = (connection) => connection.kind === 'main';
	const boxes = new Map();
	for (const node of steps) {
		const into = workflow.connections.filter((connection) => connection.target.nodeId === node.id);
		const from = workflow.connections.filter((connection) => connection.source.nodeId === node.id);
		const ports = (list, side) => [...new Set(list.map((connection) => connection[side].port))];
		const order = (a, b) => (a === 'true' ? -1 : b === 'true' ? 1 : a.localeCompare(b, 'en', { numeric: true }));
		// Sockets stand in the order of what is plugged into them, so no wires cross.
		const placeOf = (connection) => steps.find((other) => other.id === connection.source.nodeId).position.x;
		const attached = ports(into.filter((connection) => !isMain(connection)).sort((a, b) => placeOf(a) - placeOf(b)), 'target');
		const kind = attached.length > 0 ? 'hub' : from.some((connection) => !isMain(connection)) ? 'attachment' : into.length === 0 ? 'trigger' : 'step';
		const width = kind === 'hub' ? Math.min(240, Math.max(144, 48 * attached.length, 66 + node.name.length * 6.6)) : kind === 'attachment' ? ROUND : TILE;
		boxes.set(node.id, {
			node,
			kind,
			x: node.position.x,
			y: node.position.y,
			width,
			height: kind === 'hub' ? HUB : width,
			look: lookOf(node.type),
			inputs: ports(into.filter(isMain), 'target').sort(order),
			outputs: ports(from.filter(isMain), 'source').sort(order),
			attached,
		});
	}

	const pitch = (index, count) => (index - (count - 1) / 2) * PITCH;
	const input = (box, port) => [box.x, box.y + box.height / 2 + pitch(box.inputs.indexOf(port), box.inputs.length)];
	const output = (box, port) => [box.x + box.width, box.y + box.height / 2 + pitch(box.outputs.indexOf(port), box.outputs.length)];
	const socket = (box, port) => [box.x + (box.width * (box.attached.indexOf(port) + 0.5)) / box.attached.length, box.y + box.height];

	const wires = workflow.connections.map((connection) => {
		const source = boxes.get(connection.source.nodeId);
		const target = boxes.get(connection.target.nodeId);
		if (isMain(connection)) return { ...wire(...output(source, connection.source.port), ...input(target, connection.target.port)), attached: false };
		return { d: curve(source.x + source.width / 2, source.y, ...socket(target, connection.target.port), true), low: 0, attached: true };
	});

	const labels = [];
	if (!small) {
		for (const box of boxes.values()) {
			for (const port of box.outputs) {
				const text = port === 'main' ? '' : (box.node.parameters.categories?.values?.[port]?.category ?? portNames[port] ?? '');
				const [x, y] = output(box, port);
				if (text) labels.push({ text, x: x + 9, y: y - 7, anchor: 'start' });
			}
			for (const port of box.attached) {
				const [x, y] = socket(box, port);
				labels.push({ text: portNames[port] ?? port, x, y: y + 18, anchor: 'middle' });
			}
		}
	}

	const edges = [...boxes.values()].map((box) => (small ? [box.x, box.y, box.x + box.width, box.y + box.height] : [box.x - 34, box.y, box.x + box.width + 34, box.y + box.height + (box.kind === 'hub' ? 26 : 58)]));
	const pad = small ? 26 : 28;
	const x = Math.min(...edges.map((edge) => edge[0])) - pad;
	const y = Math.min(...edges.map((edge) => edge[1])) - pad;
	return {
		x,
		y,
		width: Math.round(Math.max(...edges.map((edge) => edge[2])) + pad - x),
		height: Math.round(Math.max(...edges.map((edge) => edge[3]), ...wires.map((one) => one.low)) + pad - y),
		wires,
		labels,
		boxes: [...boxes.values()].map((box) => ({
			...box,
			lines: lines(box.node.name),
			dots: [...box.inputs.map((port) => input(box, port)), ...box.outputs.map((port) => output(box, port))],
			sockets: [...box.attached.map((port) => socket(box, port)), ...(box.kind === 'attachment' ? [[box.x + box.width / 2, box.y]] : [])],
		})),
	};
}
