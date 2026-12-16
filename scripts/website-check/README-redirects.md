# Redirect check for the docs move

`redirects.mjs` checks that every old docs link still works after the docs
moved from `sharko.readthedocs.io` to `docs.sharko.dev`.

It reads every `sharko.readthedocs.io` link found in the `v4.2.1` tag (with
`git grep` on the tag, so it does not matter what the branch looks like now).
For each link it asks the server and requires three things:

1. The answer is a redirect.
2. The last page is on `docs.sharko.dev`, at the same path as the old link.
   (The bare site root may land on `/` or `/en/latest/`.)
3. The last answer is 200.

Run it from anywhere inside the repo. It needs Node 18 or newer and no packages.

```sh
node scripts/website-check/redirects.mjs              # check every link
node scripts/website-check/redirects.mjs --tag v4.2.1 # pick another tag
node scripts/website-check/redirects.mjs --list       # only print the links
```

Exit code 0 means every link passes. 1 means at least one link fails (each
failing link is printed with the reason). 2 means the check could not run, for
example the tag is missing or it found no links.

It cannot pass until the domain is set up and Read the Docs redirects the old
address. Until then it fails on purpose, with one line per link.
