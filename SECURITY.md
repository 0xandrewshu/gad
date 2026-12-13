# Security

## Report a problem

Please report it privately: on the repo's **Security** tab, choose **Report a vulnerability**
([direct link](https://github.com/0xandrewshu/gad/security/advisories/new)). Don't open a public issue. This is one
person's project, so there's no promised response time, but security reports come first.

Only the latest release gets fixes. gad updates itself to it, unless you turned that off.

## What gad trusts

gad is for one person, on a computer only they use. Know this before you run it:

- **The agents `gad serve` starts have a full shell with your permissions,** and don't ask before a command.
- **The page and its API have no login.** They listen on 127.0.0.1 only, and refuse requests from other web sites, but any
  account or program on the computer can use them, also to run an agent as you. Never expose them to the internet.
- **gad updates itself** from this repo's GitHub releases, about once a day. The checksum it compares comes from the same
  release, so it catches a broken download, not a release that someone else published. `auto = false` under `[update]` in
  `~/.config/gad/config.toml` turns updates off.

[The README](README.md#security) has the details. A way around one of these limits is a security problem: for example, a web
site that reaches the API, a repo you only cloned that makes gad run its code, or a machine that gets in without a token.
