# ai-core

Gangolf's chat brain: a small Go service that consumes producer-pushed message events, keeps a short per-channel window of the conversation, asks the processor to answer new lines and posts the answer back. Gangolf may also decide he has nothing to add, in which case nothing is posted.

The core keeps one authenticated SSE subscription for `message.created,message.updated`. It reads Twitch chat lines, and lines of any other service that carry neither Twitch source data nor delivery data; lines of channels not in `GANGOLF_CHANNELS` are ignored. Healthy operation has no periodic message discovery or per-turn history query. One settle timer batches pending messages for two seconds. A targeted ordered stream fence after each turn keeps messages committed during the turn as context; only messages after that fence can start the next turn.

Startup and reconnect subscribe first, then perform one finite recent-history reconciliation and consume its fence before enabling replies. History and buffered events through that boundary are context-only, so reconnect never replays an interrupted public reply. The live feed has no replay guarantee. EOF, reset, malformed frames or overflow cancel the current generation and its active model/post operation. Authorization denial stops synchronization; transport failures reconnect with capped backoff. A public post already accepted before cancellation cannot be retracted or automatically retried.

Each generation retains at most 32,000 observation identities and a reader backlog of 64 frames/8 MiB. History reconciliation has a 30-second budget, at most 64 pages of 500 rows, and an 8 MiB response limit. Overflow abandons synchronization rather than evicting IDs and permitting replay. Readable-ID edits do not become new work. A retained unreadable observation may become readable once within its original seven-minute age and observation lifetime; unknown or expired updates cannot start a reply. Other inherited window/roster state is not a whole-process memory cap.

## Configuration

All configuration is environment variables.

| Variable | Required | Meaning |
|---|---|---|
| `GANGOLF_API_KEY` | yes | message API key; never put it in the image or the repo |
| `GANGOLF_CHANNELS` | yes | comma-separated `service/channel` list Gangolf answers in |
| `GANGOLF_ROUTES` | no | comma-separated `service/channel=targets` entries; unset means every channel is answered in itself (see Routing) |
| `GANGOLF_MIN_WORDS` | no | comma-separated `service/channel=n` entries; a line from that source with fewer than `n` words never starts a run (see Word threshold); unset means no threshold |
| `GANGOLF_API_URL` | no | message API base, default `https://gangolf.mamgo.io/api` |
| `GANGOLF_BOT_NAME` | no | Gangolf's speaker name, default `GangolfBot` |
| `PROCESSOR_URL` | no | processor base, default `http://gangolf:8080` |
| `PROCESSOR_SUBJECT` | no | node the processor anchors on, default `1090` |
| `PROCESSOR_MEMORY_CONFIG` | yes | positive config node ID for the dedicated private memory policy with Processor `note.mode=decision`; no default; missing or blank fails startup |
| `PROCESSOR_CONFIG` | no | id of the `processor-config` node sent with every run, default `17607` (Gangolf's config) |
| `PROCESSOR_RECALL_PROCESS_ID` | no | comma-separated `service/channel=process id` entries, one process per channel; it reads the channel's lookup sheet once after start, for at most 1.5 s, and again on the next turn if that fails; before each reply the people and words on show are compared with the sheet; needs `PROCESSOR_PROCESS_ID`; set together with the next variable |
| `PROCESSOR_MEMORY_CHAT_PROCESS_ID` | no | chat process used when something on the sheet fits; if nothing fits or there is no usable sheet, and for every retry, the ordinary chat process is used |

Private memory review runs after a confirmed public post or an accepted IRC submission (whose visibility remains unconfirmed), using frozen speaker statements with generated assistant replies excluded from its evidence. Its response never reaches chat. One worker has one waiting slot; new jobs are dropped when busy, and each review has a 60-second timeout with no retry. Shutdown cancels active review and discards waiting work. A timeout leaves remote persistence unknown. Every valid deployment starts the memory worker. Review shares model capacity with chat; deployment requires a compatible Processor and measured memory quality and latency.

## Routing

By default a line is answered in the channel it was written in. `GANGOLF_ROUTES` changes that per source channel: an entry `service/channel=targets` copies the source's lines into the conversation of each target, and the answer is posted to the target. `targets` is `*` (every channel that answers its own lines) or one or more `service/channel` joined by `|`.

```
GANGOLF_CHANNELS=Twitch/rugenforth,localhost/host
GANGOLF_ROUTES=localhost/host=*
```

- Every source and every target must be listed in `GANGOLF_CHANNELS`, and a source may appear once.
- A channel routed away from itself has no conversation of its own and is never posted to, so a meta channel such as `localhost/host` needs a route. Listing it in `GANGOLF_CHANNELS` without one answers it into itself.
- A target must answer its own lines: it cannot itself be routed elsewhere. `*` is only allowed when at least one channel does.
- With several targets each channel's conversation answers on its own, so the same line can get a different answer, or silence, in each.
- A speech fragment can start a run before the next fragment of the same sentence arrives. The continuation is then read as context only.
- A startup error names the variable and the offending entry and exits with code 1.

## Word threshold

`GANGOLF_MIN_WORDS=localhost/host=4` stops lines from that source with fewer than 4 words from starting a run. The threshold belongs to the source: it follows the line into every target, and a channel without an entry has none, so a one-word Twitch line still starts a run.

- A word is a whitespace-separated token with at least one letter or digit: `uh...` is one word and `...` is none.
- A short line is not dropped. It joins the conversation as a pending line, so a long line written within the settle time carries it into the run in order, and a short line that starts nothing shows up in the history of the next run.
- A batch runs only if at least one of its lines can start a run and is not written to someone else (the addressee gate); it then runs with all its lines, short ones included. A batch made only of short lines logs `outcome=too-short`. If every line that can start a run is written to someone else, it logs `outcome=addressed-elsewhere`, also when short lines are in the batch. Neither makes a run, and the lines stay as context for the next run.
- The minimum is at least 1; `1` only stops lines without any word.

## Build and run

The external environment file must include `PROCESSOR_MEMORY_CONFIG=<dedicated memory policy node ID>` alongside `GANGOLF_API_KEY` and `GANGOLF_CHANNELS`. Provision that policy on the configured Processor before deploying. Use its dedicated policy ID rather than the ordinary chat config ID (`17607` by default). Missing, blank, nonnumeric or nonpositive values and integer overflow fail startup; there is no worker disable setting.

```
docker build -t gangolf-ai-core ai-core
docker run -d --restart unless-stopped --name ai-core --add-host gangolf:host-gateway --env-file <env file outside any checkout> gangolf-ai-core
```
