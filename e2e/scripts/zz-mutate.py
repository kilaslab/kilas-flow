import re
def r(p,a,b):
    s=open(p).read(); assert a in s,(p,a); open(p,'w').write(s.replace(a,b))
E='web/src/lib/components/workflow-editor/'
r(E+'workflow-editor.svelte',"return afterNextPaint(() => (inspectorFilled = true));","inspectorFilled = true;")
r(E+'workflow-editor.svelte'," will-change-[opacity]","")
r(E+'workflow-editor.svelte',"flow.setZoom(1, { duration: canvasDuration() })","flow.setZoom(1)")
r(E+'node-picker.svelte',"rowsToFill(globalThis.innerHeight)","rowsToFill(99999)")
r(E+'webhook-address.svelte',"{'0'.repeat(address.urlLength)}","")
for l in ["	.kf-run-badge-icon,\n","	.kf-edge-running .svelte-flow__edge-path,\n	.svelte-flow__edge-path.kf-edge-running,\n"]: r('web/src/app.css',l,'')
