# Lookup sheet

What Gangolf looks up before a reply comes from one node per channel, the lookup sheet. `lookup_sheet.py` builds it from the
recorded chats, `lookup_stream.py` shows what happened in a stream. Python 3.9+, standard library only. Design and sheet
format: DiVoid #45932.

Both read credentials from the running containers through `DOCKER_HOST` and never print or store them. Only `publish` writes,
and only to Gangolf's DiVoid. They print counts, ids and keys, never chat text.

The private folder holds recorded chat. It must exist with mode 0700 and lie outside every checkout; use a new one per build.
The kept list of meanings (`--meanings`) is private too and is not in this repository. `purge` changes that file: it takes
dropped meanings out, so that a later build does not list them again. Other copies of the list are not touched.

## Build

```sh
export DOCKER_HOST=tcp://gangolf:2375 GANGOLF_LOOKUP_DIR=/private/lookup
python3 -B lookup_sheet.py fetch
```

1. Give each batch in `in/list/` to a listing agent with `lookup_lister.md`, one after the other, because each reads the
   lists before it. Then:

   ```sh
   python3 -B lookup_sheet.py check
   python3 -B lookup_sheet.py build --meanings /private/meanings.json
   python3 -B lookup_sheet.py reader
   ```

2. Give all of `in/reader/` to **one fresh** agent with `lookup_reader.md`. It judges every statement, meaning, channel fact
   and habit. Then:

   ```sh
   python3 -B lookup_sheet.py apply      # note "entries read" and "dropped by the reader" for the report
   python3 -B lookup_sheet.py publish    # prints the sheet node id for prepare_chat_recall_publication.py --sheet
   python3 -B lookup_sheet.py purge
   ```

`apply` and `publish` refuse while a single entry has no verdict. A verdict belongs to the exact text: after a new `build`,
`reader` writes out only the entries that are new or changed. ai-core reads the sheet once, so restart it after `publish`,
with no stream running.

`publish` keeps the id of a node as long as its name stays. A live publish empties every other page and sheet linked to the
channel's anchor, whatever its name, so a forgotten entry cannot stay on a renamed page or on a look (`publish --look`). It
prints how many it emptied. A renamed page or sheet is replaced by a new node: if the sheet id changed, the process that reads
it must be published again.

Do not rename the anchor `Lookup anchor <service>/<channel>`. If only the anchor was renamed, `publish` stops; give it its name
back. If the anchor **and** the sheet were renamed, `publish` does not notice: it starts new nodes, the old ones keep everything,
also what was to be forgotten, and the live process still reads the old sheet. So compare the printed `anchor` and `sheet` ids
with those of the last publish. If both are new although nothing was set up anew, give the old nodes their names back, delete the
new ones and publish again.

`purge` deletes the recorded chat, the agents' inputs and lists, and the text of every dropped entry. The remaining
`build/entries.json` holds what is stored, so the steps below still work. Note the counts of `apply` first: afterwards the
dropped entries no longer appear in them.

## After a stream

```sh
python3 -B lookup_stream.py counts --since 2026-01-31T18:00:00Z --until 2026-01-31T23:00:00Z
python3 -B lookup_stream.py forget --since 2026-01-31T18:00:00Z
```

Both need the folder the live sheet was built in. Run `counts` first, before the sheet is built anew.

- **counts:** replies with a look-up, how often each entry was passed on, and the delay. Run it before the container is
  replaced, because its log goes with it. An entry counts when it was *passed on* to the model; whether the reply used it is
  not in the log. A person's habit is passed on whenever that person is on show, so read the replies before calling it
  harping. A retry is only seen when ai-core logged its reason, so "replies with a look-up" can be slightly too high.
- **forget:** goes by wording. It lists many lines that ask nothing, and it can miss a request in words it does not know, so
  look through the chat with Gangolf as well. Read `forget.txt` in the private folder. For each real request, put the key of the entry on its own line in
  `drop.txt`, then run `apply`, `publish` and `purge`, and restart ai-core. A key that names nothing stops all of them.
  Report how many requests were real and how many were carried out.

`drop.txt` belongs to its folder. A new build in a new folder lists the chats again, and the listing agents record requests to
forget found there; check with `forget --since` the first chat that none was missed before publishing.

## Tests

```sh
env -u DOCKER_HOST python3 -B -m unittest test_lookup_sheet test_lookup_stream
```
