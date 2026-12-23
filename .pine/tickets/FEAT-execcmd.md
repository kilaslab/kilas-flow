---
id: FEAT-execcmd
title: 'Execute Command node: programs on the server, for its owner'
status: done
priority: high
labels:
    - nodes
    - security
    - n8n-import
created: "2026-12-23T04:45:00Z"
updated: "2026-12-23T06:00:00Z"
---

# Description

Templates that render video or convert files call a program such as FFmpeg through
n8n's Execute Command, and stopped at a placeholder here. On a server of one's own
that is the owner's risk to take. In a SaaS that embeds KilasFlow it must not be
there unless whoever runs it says so.

# Acceptance Criteria
- [x] The node is in the server's own workspace with nothing to configure, once people have to sign in; `commands.mode` switches it on without that, or off.
- [x] Every other tenant is without it, also after an upgrade and with an old allow list, until the operator grants it by name. Embed sessions and scoped keys never have it.
- [x] A customer's command reaches its workspace's folder and no network, or does not run.
- [x] A command never sees the server's variables, and ends with all it started at a limit, a cancel or the server's death.
- [x] Import and export; the import points out a command with an expression in it.
- [x] An image with a shell, FFmpeg and fonts, which CI builds and makes a video in.

# Decisions
- **Sign-in decides, not a switch.** Without sign-in the server's port is a shell for whoever reaches it, a page in the owner's browser included.
- **A type can be the server's own workspace's (`HomeOnly`)**, decided where `nodes.deny` is, so the catalogue, the compiler and the claim agree. An allow list does not grant it.
- **The Coding Agent's supervisor, domain and system call filter are shared.** Landlock leaves out a file's mode, owner and times and another process's limits, and all commands share the server's user. A review reached them; the filter that closes them went to both nodes.
- **Root refuses a customer's command**: it may change any file's mode through one it only reads.
- **Variables and arguments, not escaping**: an expression in a command line is the shell's to read, as in n8n.

# Not done
- Disk space of a granted tenant is not bounded.
- Confinement needs Linux 6.12. macOS and Windows run the owner's commands only, and Windows has no shell mode.
- SSH, FTP, writing binary files outside `files.root` and watching a local folder stay absent.
