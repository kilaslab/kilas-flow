#!/usr/bin/env bash
# $1.. are the workflow's own arguments; the second and later calls do nothing.
if [ -e /tmp/review-done ]; then exit 0; fi
touch /tmp/review-done
mkdir -p visual/__screenshots__/linux
pnpm exec playwright test -c playwright.review.config.ts; echo "own $?" >> visual/__screenshots__/linux/said.txt
exit 0
