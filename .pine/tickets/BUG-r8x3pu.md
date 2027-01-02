---
id: BUG-r8x3pu
title: Regular expressions in Code steps give wrong results without an error
status: done
priority: high
labels:
    - code
created: "2027-01-01T18:10:00Z"
updated: "2027-01-01T19:10:00Z"
---

# Description

Four faults of the JavaScript engine, in 0.1.0 too:

- `/\p{L}+/u` and every other `\p{…}` matched nothing. A Code step refused them for it, with an error that said so. It runs them now.
- With the flag `g`, `match` and `replace` left out an empty match right behind another one: `'foo'.replace(/o*/g, 'x')` gave `xfx`, and JavaScript gives `xfxx`.
- `split` by a pattern that can be empty gave empty texts: `'é1b'.split(/\d*/)` gave `é`, an empty text and `b`.
- `replace` with the flag `u` but without `g` could replace every match.

Expressions are not affected. They give JavaScript's answer, or an error that says what they can't do.

# Acceptance Criteria
- [x] `TestRegexpsLikeNode`, `TestPropertiesCoverTheCharactersTheyShould`, `TestPropertiesOfCharactersInARegExp`
- [x] Run once by hand: about 600 names of properties, each over every character, as in Node.js 22
- [x] Run once by hand: 110,000 random calls. 11,356 differed from Node.js before, 342 do now: what a group holds after a repeat that matched nothing, and `\B` inside an emoji

# Related Files
third_party/goja/regexp.go, third_party/goja/builtin_regexp.go, third_party/goja/regexp_properties.go
