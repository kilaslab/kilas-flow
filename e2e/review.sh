#!/usr/bin/env bash
# $1.. are the workflow's own arguments; the second and later calls do nothing.
if [ -e /tmp/review-done ]; then exit 0; fi
touch /tmp/review-done
mkdir -p visual/__screenshots__/linux
pnpm exec playwright test -c playwright.review.config.ts; echo "own $?" >> visual/__screenshots__/linux/said.txt
KILASFLOW_E2E_PREBUILT=1 timeout 1500 pnpm exec playwright test embed- editor- canvas- human-review form-pause ai-logs hosted-chat smoke agent-tool workflow-executions step-after-reload run-files execut chat live-backend trigger-status 2>&1 | tail -150 | tee visual/__screenshots__/linux/suite.txt
exit 0
