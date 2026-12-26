#!/usr/bin/env python3
"""What to look at after a stream with the lookup on (design: DiVoid #45932). Reads only; changes nothing.

usage: export GANGOLF_LOOKUP_DIR=<the folder the live sheet was built in>
       python3 -B lookup_stream.py counts --since 2026-01-31T18:00:00Z --until 2026-01-31T23:00:00Z [--log FILE]
       python3 -B lookup_stream.py forget --since 2026-01-31T18:00:00Z

  forget   write the lines that may ask to forget something to forget.txt in the private folder, each with the lines before
           it and the stored entries of that person. It goes by wording: it lists many lines that ask nothing, and it can miss
           a request worded in a way it does not know. A person decides and carries out.
  counts   from ai-core's log (docker logs, or a saved file): replies with a look-up, how often each entry was passed on,
           and the delay. The log holds keys and numbers, never text; the kind of a key comes from the build.

Give the times of one stream: the counts are per run."""
import argparse
import collections
from datetime import datetime, timezone
import json
from pathlib import Path
import re
import statistics
import subprocess

import lookup_sheet as sheet

ASKS = re.compile(r"""\b(?:forg[eo]t\w*|unremember|unlearn|memor\w+|private\w*|secret\w*|confidential|personal|disregard|nevermind
        |never\ mind|delet\w+|eras\w+|wip(?:e|ed|ing)|redact|retract|vergiss\w*|vergess\w*|lösch\w*)\b
    | \b(?:off\ the\ record|between\ (?:us|you\ and\ me)|to\ yourself|(?:shouldn't|should\ not)\ have\ (?:said|told|written))\b
    | \b(?:scratch|strike|drop|ignore|remove|clear|cut|undo|unsay|skip|leave|take|get\ rid\ of|lose)\ (?:\w+\ ){0,4}
          (?:that|this|it|me|my|what|those|these|everything|anything|all)\b
    | \b(?:\w+n't|dont|not|no|never|stop|quit|without|nobody|noone|rather|wish|nicht|nie|kein\w*)\b\W+(?:\w+\W+){0,8}?
          (?:remember|mention|repeat|tell|told|say|said|shar|stor|sav|keep|record|log|not[ei]|writ|wrot|bring|us(?:e|ing)|talk
             |quot|post|spread|remind|refer|know|merk|speicher|erwähn|sag|erzähl|schreib)\w*""",
                  re.IGNORECASE | re.VERBOSE)
BEFORE = 5
OFTEN = 3
RETRY = ("repeat detected; requesting a fresh answer", "run failed", "unsafe reply replaced")
REPLIED = ("replied", "submitted", "neutral-degraded")
NO_RUN = ("too-short", "addressed-elsewhere")


def moment(value):
    """An ISO time with a zone. Go writes 1 to 9 digits after the point; Python before 3.11 reads only 3 or 6."""
    parsed = datetime.fromisoformat(re.sub(r"\.(\d+)", lambda m: "." + m[1][:6].ljust(6, "0"), value).replace("Z", "+00:00"))
    if parsed.tzinfo is None:
        raise ValueError("a time needs a zone, for example 2026-01-31T18:00:00Z")
    return parsed


def instant(value):
    try:
        return moment(value)
    except ValueError as error:
        raise argparse.ArgumentTypeError(str(error)) from None


def zulu(at):
    return at.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def asks_to_forget(text):
    return ASKS.search(text.replace("’", "'")) is not None


def forget_report(lines, built):
    """(number of lines found, text). `built` holds the entries that are stored now."""
    out, found = [], 0
    for n, line in enumerate(lines):
        if not sheet.is_person(line) or not asks_to_forget(line["text"]):
            continue
        found += 1
        out.append(f"=== {found}: message {line['id']} ===")
        out += [mark + f"{sheet.when(l['atMs'])} | {l['speaker']} | {l['text']}"
                for l in lines[max(0, n - BEFORE):n + 1] for mark in ("> " if l is line else "  ",)]
        person = built["persons"].get(line["uid"], {"habits": [], "statements": []})
        entries = person["statements"] + [e for e in built["general"] if e["uid"] == line["uid"]] + person["habits"]
        out += [f"  stored: {e['key']} | {e['sentence']}" for e in entries] or ["  stored: nothing by this person"]
        out.append("")
    return found, "\n".join(out)


def live_build():
    if not (sheet.private() / "build" / "entries.json").exists():
        raise SystemExit("no build/entries.json in GANGOLF_LOOKUP_DIR: use the folder the live sheet was built in")
    return sheet.load("build/entries.json")


def forget(args):
    built, _ = sheet.judged(live_build())
    lines = sheet.freeze(sheet.decode(sheet.stored_messages(sheet.message_api(), zulu(args.since)), built["channel"]))
    found, text = forget_report(lines, built)
    sheet.write("forget.txt", text)
    print("lines since then", len(lines), "that may ask to forget", found)
    print("read", sheet.private() / "forget.txt")


def log_rows(text, since, until):
    """ai-core's JSON log lines in the time given, in order."""
    rows = []
    for raw in text.split("\n"):
        try:
            row = json.loads(raw)
            at = moment(row["time"])
        except (ValueError, KeyError, TypeError, AttributeError):
            continue
        if at >= since and (until is None or at < until):
            rows.append(row)
    return rows


def count(rows, channel):
    """Each "turn" line closes the "lookup" line before it. A look-up without a turn was cut off by a stop."""
    service, name = channel.split("/")
    looked, retried, replies, keys, silent = None, False, [], collections.Counter(), 0
    outcomes = collections.Counter()
    for row in rows:
        if (row.get("service"), row.get("channel")) != (service, name):
            continue
        if row["msg"] == "lookup":
            looked, retried = row, False
            outcomes[row["outcome"]] += 1
        elif row["msg"] in RETRY:
            retried = True
        elif row["msg"] == "turn":
            if row["outcome"] in REPLIED:
                used = looked is not None and looked["outcome"] == "used"
                replies.append({"used": used, "retried": retried, "tookMs": row["tookMs"],
                                "lookupMs": None if looked is None else looked["tookMs"]})
                if used and not retried:
                    keys.update(set(looked["keys"]))
            elif row["outcome"] not in NO_RUN:
                silent += 1
            looked, retried = None, False
    return {"replies": replies, "keys": keys, "without a reply": silent, "outcomes": outcomes}


def spread(values):
    return f"median {statistics.median(values):.0f} ms, most {max(values)} ms" if values else "none"


def report(counted, kinds):
    """`kinds` names the kind of every key of the build, also of entries dropped since."""
    replies, keys = counted["replies"], counted["keys"]
    used = [r for r in replies if r["used"] and not r["retried"]]
    habits = {key: n for key, n in keys.items() if kinds.get(key) == "habit"}
    again = {key: n for key, n in habits.items() if n > 1}
    often = sorted(((n, key) for key, n in keys.items() if n > OFTEN), key=lambda pair: (-pair[0], pair[1]))
    out = [f"replies {len(replies)}",
           f"replies with a look-up {len(used)}",
           f"replies whose retry went out without it {sum(r['used'] and r['retried'] for r in replies)}",
           f"runs without a reply {counted['without a reply']}",
           "look-ups " + (", ".join(f"{name} {n}" for name, n in sorted(counted["outcomes"].items())) or "none"),
           f"different habits passed on {len(habits)}, more than once {len(again)}, most often {max(habits.values(), default=0)}",
           f"entries this build does not know {sum(key not in kinds for key in keys)}",
           "added delay per reply (look-up): " + spread([r["lookupMs"] for r in replies if r["lookupMs"] is not None]),
           "model time with a look-up: " + spread([r["tookMs"] for r in used]),
           "model time without: " + spread([r["tookMs"] for r in replies if not r["used"]]),
           f"entries passed on in more than {OFTEN} replies {len(often)}"]
    return "\n".join(out + [f"  {key} {n}" for n, key in often])


def core_log(since, until):
    command = ["docker", "logs", "--since", zulu(since)] + (["--until", zulu(until)] if until else []) + [sheet.CORE_CONTAINER]
    result = subprocess.run(command, capture_output=True, text=True)
    if result.returncode:
        raise SystemExit(f"docker logs {sheet.CORE_CONTAINER} failed; is DOCKER_HOST set?")
    return result.stdout


def counts(args):
    built = live_build()
    if args.log:
        text = Path(args.log).read_text(encoding="utf-8")
    else:
        text = core_log(args.since, args.until)
    rows = log_rows(text, args.since, args.until)
    if not rows:
        raise SystemExit("no log line of ai-core in that time")
    print("log from", rows[0]["time"][:19], "to", rows[-1]["time"][:19])
    print(report(count(rows, built["channel"]), built["keys"]))


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest="command", required=True)
    actions = {"forget": forget, "counts": counts}
    subs = {name: commands.add_parser(name) for name in actions}
    for sub in subs.values():
        sub.add_argument("--since", type=instant, required=True, help="start, ISO time with zone")
    subs["counts"].add_argument("--until", type=instant, help="end; default now")
    subs["counts"].add_argument("--log", help="a saved log file instead of docker logs")
    args = parser.parse_args(argv)
    actions[args.command](args)


if __name__ == "__main__":
    main()
