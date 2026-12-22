#!/bin/bash
# axe and Lighthouse over a few pages; results next to the shots
set -u
out="$OUT"; cd "$(dirname "$0")/.."
SERVE_ONLY=1 node lab/shots.mjs & S=$!; sleep 1
export CHROME_PATH="$(cd e2e && node -e 'console.log(require("@playwright/test").chromium.executablePath())')"
run() { npx --yes lighthouse@13 "http://127.0.0.1:4600$1" --quiet --chrome-flags="--headless=new --no-sandbox" --output=json --output-path="$out/lh-$2.json" $3 >/dev/null 2>"$out/lh-$2.err"; node -e 'const r=JSON.parse(require("fs").readFileSync(process.argv[1]));const c=r.categories;console.log(process.argv[2],Object.values(c).map(x=>x.id+" "+Math.round((x.score??0)*100)).join(", "),"| LCP",r.audits["largest-contentful-paint"].displayValue,"CLS",r.audits["cumulative-layout-shift"].displayValue,"TBT",r.audits["total-blocking-time"].displayValue,"bytes",r.audits["total-byte-weight"].displayValue);for(const a of Object.values(r.audits))if(a.score!==null&&a.score<0.9&&!["metricSavings"].includes(a.scoreDisplayMode))console.log("   -",a.id,a.score,a.displayValue??"")' "$out/lh-$2.json" "$2" >> "$out/audit.txt"; }
run /kilas-flow/ home-phone ""
run /kilas-flow/ home-desk "--preset=desktop"
run /kilas-flow/start/install/ install-phone ""
kill $S; rm -f "$out"/lh-*.json; cat "$out/audit.txt"
