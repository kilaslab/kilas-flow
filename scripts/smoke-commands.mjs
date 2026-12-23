// The workflow of smoke-commands.sh: write a subtitle file, burn it into a video
// with FFmpeg, look at the result with ffprobe, and read the file back.
const api = process.env.KILASFLOW_SMOKE_URL;

async function call(method, path, body) {
	const response = await fetch(api + path, { method, headers: { 'content-type': 'application/json' }, body: body && JSON.stringify(body) });
	const text = await response.text();
	if (!response.ok) throw new Error(`${method} ${path}: ${response.status} ${text}`);
	return text ? JSON.parse(text) : undefined;
}

const subtitles = `[Script Info]
ScriptType: v4.00+
PlayResX: 270
PlayResY: 480

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, Alignment
Style: Quote,Noto Sans Thai,28,&H00FFFFFF,5

[Events]
Format: Start, End, Style, Text
Dialogue: 0:00:00.00,0:01:00.00,Quote,ที่นี่ "$(id)"
`;
const render =
	'printf %s "$SUBTITLES" > smoke.ass && ' +
	'ffmpeg -y -v error -f lavfi -i color=navy:s=270x480:d=1 -f lavfi -i sine=d=1 -vf ass=smoke.ass:shaping=complex -c:v libx264 -c:a aac smoke.mp4 && ' +
	"ffprobe -v error -show_entries stream=codec_name,width,height -of csv=p=0 smoke.mp4 && fc-match 'Noto Sans Thai' && env";

const node = (id, type, parameters, x) => ({ id, name: id, type, typeVersion: 1, position: { x, y: 0 }, parameters });
const link = (source, target) => ({ id: source + target, kind: 'main', source: { nodeId: source, port: 'main' }, target: { nodeId: target, port: 'main' } });
const workflow = await call('POST', '/workflows', {
	schemaVersion: 1,
	name: 'Smoke',
	settings: {},
	nodes: [
		node('Start', 'kilasflow.manual', {}, 0),
		node('Render', 'kilasflow.executeCommand', { command: render, variables: { values: [{ name: 'SUBTITLES', value: subtitles }] } }, 200),
		node('Read', 'kilasflow.readWriteFile', { operation: 'read', fileSelector: 'smoke.mp4' }, 400)
	],
	connections: [link('Start', 'Render'), link('Render', 'Read')]
});
const run = await call('POST', `/workflows/${workflow.id}/run`, {});
let execution;
for (let attempt = 0; attempt < 240; attempt++) {
	execution = await call('GET', `/executions/${run.id}`);
	if (!['queued', 'running'].includes(execution.status)) break;
	await new Promise((resolve) => setTimeout(resolve, 250));
}
const told = JSON.stringify(execution);
if (execution.status !== 'succeeded') throw new Error(told);
for (const wanted of ['h264,270,480', 'aac', 'NotoSansThai', 'video/mp4']) {
	if (!told.includes(wanted)) throw new Error(`the run does not hold ${wanted}: ${told}`);
}
if (told.includes('KILASFLOW_') || told.includes(process.env.KILASFLOW_SMOKE_SECRET)) throw new Error(`the command saw the server's settings: ${told}`);
