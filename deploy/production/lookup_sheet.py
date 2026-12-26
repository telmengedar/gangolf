#!/usr/bin/env python3
"""Build the person pages, the channel page and the lookup sheet from the recorded chats (design: DiVoid #45932).

usage: GANGOLF_LOOKUP_DIR=<private folder> python3 -B lookup_sheet.py <command>        order and hand steps: LOOKUP_SHEET.md

  fetch                    read the stored chat lines, number them and write the listing agent's batches
  check                    validate the listing agent's files (out/list/)
  build [--up-to-chat N]   list every entry that may be stored: statements, meanings, channel facts and counted habits
  reader                   write every entry the reader has not judged yet (in/reader/)
  apply                    leave out what the reader or drop.txt drops, print the counts, write the result to look at
  publish [--look]         the same, then write it to Gangolf's DiVoid, the sheet last; prints the sheet node id
  purge                    delete the recorded chat, the agents' inputs and lists, and the text of every dropped entry,
                           also from the kept list of meanings

Chats are numbered from 0, split after 60 minutes of silence. --up-to-chat N is inclusive: nothing said in a later chat
(statement, repeat, correction, forget, name or habit count) has any effect.

Everything printed is counts, ids and keys, never chat text, names or words. All text stays in the private folder (files 0600).
drop.txt (optional, one entry key per line) removes entries by hand, for "forget that"."""
import argparse
import collections
import hashlib
import itertools
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone

from import_memory import NoRedirect

CHANNEL = "Twitch/85767945"
API_CONTAINER, CORE_CONTAINER = "gangolf-production-api", "gangolf-production-ai-core"
GRAPH = "http://gangolf:8091/api"
BOT_AUTHOR = "GangolfBot"
GAP_MS = 60 * 60000
LIST_LINES, READER_ENTRIES = 500, 200
MIN_LINES, MIN_USES, MIN_CHATS, MIN_RATIO, MAX_PHRASE = 50, 5, 3, 2.0, 4
PAGE_HABITS, SHEET_HABITS, CANDIDATE_HABITS = 3, 2, 6
SHEET_LIMIT, SENTENCE_LIMIT = 28000, 160
SINGLE = "single-emote"
PAGE_TYPE = "text/markdown; charset=utf-8"
STORES = ("person-page", "channel-page", "lookup-sheet")
BOTS = ("gangolf", "gangolfbot", "nightbot", "streamelements", "streamlabs", "moobot", "fossabot")
OWN_NAMES = ("gangolf", "gangolfbot")
KINDS = ("self", "channel")
TOPICS = ("health", "family", "money", "politics", "religion", "sexuality", "whereabouts", "real_name", "contact",
          "third_party", "instruction")
EDGE = ".,!?;:\"'()[]{}<>*~…“”„‘’-"
FILLERS = frozenset("""
a about after again all almost already also always am an and any anyone anything anyway are aren't around as at away back
be because been before being both but by came can can't cannot come comes coming could couldn't did didn't do does doesn't
doing don't done down each either else even ever every everyone everything few for from get gets getting go goes going
gone gonna got gotta had has hasn't have haven't having he he'd he'll he's her here hers him his how how's i i'd i'll i'm
i've if in into is isn't it it'd it'll it's its just kind know last least less let let's like little look looks lot lots
made make makes many may maybe me mean might mine more most much must my myself need never next no nobody none nor not
nothing now of off on once one ones only or other others our ours out over own people pretty probably put quite rather
really right said same saw say saying says see seen she she'd she'll she's should shouldn't since so some someone
something sometimes somewhere sort still stuff such sure take than that that's the their theirs them then there there's
these they they'd they'll they're they've thing things think this those though through till to too try trying two under
until up us use used very wait wanna want wants was wasn't way we we'd we'll we're we've well went were weren't what
what's when where where's which while who who's whose why will with without won't would wouldn't yet you you'd you'll
you're you've your yours yourself
actually ah aha alright aw bro btw bye cause cool cuz damn dang dont dude eh er fine good great guess guys haha hah hahaha
heh hehe hello hey hi hm hmm hmmm huh idk ikr im imo indeed lmao lmfao lol man mhm nah nice nope oh ok okay omg oof ooh ops
oops perhaps please pls ppl rofl sorry tbh thank thanks thats thx ty u uh uhh uhm um umm ur welcome whatever whoa wow wtf
xd ya yay yea yeah yep yes yo yup
""".split())


def private():
    """The private folder of one build, outside every checkout: it holds recorded chat."""
    folder = os.environ.get("GANGOLF_LOOKUP_DIR")
    if not folder:
        raise SystemExit("set GANGOLF_LOOKUP_DIR to a private folder outside the checkout")
    path = Path(folder).resolve()
    if any((parent / ".git").exists() for parent in (path, *path.parents)):
        raise SystemExit("GANGOLF_LOOKUP_DIR lies inside a checkout; recorded chat must stay outside")
    if not path.is_dir() or stat.S_IMODE(path.stat().st_mode) & 0o077:
        raise SystemExit("GANGOLF_LOOKUP_DIR must be an existing folder with mode 0700")
    return path


def replace_file(path, text):
    os.umask(0o077)
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.parent / (path.name + ".tmp")
    with open(temporary, "w", encoding="utf-8", newline="\n") as stream:
        stream.write(text)
    temporary.chmod(0o600)
    temporary.replace(path)


def write(name, text):
    replace_file(private() / name, text)


def save(name, value):
    write(name, json.dumps(value, ensure_ascii=False, indent=1))


def load(name):
    return json.loads((private() / name).read_text(encoding="utf-8"))


def jsonl(folder):
    out = []
    for path in sorted((private() / folder).glob("*.jsonl")):
        for n, text in enumerate(path.read_text(encoding="utf-8").split("\n"), 1):
            if not text.strip():
                continue
            try:
                row = json.loads(text)
            except ValueError:
                raise SystemExit(f"{path.name} line {n}: not JSON")
            if not isinstance(row, dict):
                raise SystemExit(f"{path.name} line {n}: not an object")
            out.append(row)
    return out


def one_line(text):
    return " ".join(str(text).split())


def when(ms):
    return datetime.fromtimestamp(ms / 1000, timezone.utc).strftime("%Y-%m-%d %H:%M:%S")


class Http:
    """One origin, no proxy, no redirect. The key is never printed."""

    def __init__(self, base, key):
        self.base, self._key = base, key
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())

    def req(self, method, path, body=None, ctype=None):
        request = urllib.request.Request(self.base + path, data=body, method=method)
        request.add_header("Authorization", "Bearer " + self._key)
        if ctype:
            request.add_header("Content-Type", ctype)
        try:
            with self.opener.open(request, timeout=30) as response:
                return response.status, response.read()
        except urllib.error.HTTPError as error:
            error.close()
            return error.code, b""


def container_values(container, *names):
    """Settings of a running container, kept in memory only."""
    result = subprocess.run(["docker", "inspect", "--type", "container", "--format", "{{json .Config.Env}}", container],
                            capture_output=True, text=True)
    if result.returncode:
        raise SystemExit(f"docker inspect {container} failed; is DOCKER_HOST set?")
    values = dict(item.split("=", 1) for item in json.loads(result.stdout) if "=" in item)
    if any(not values.get(name) for name in names):
        raise SystemExit(f"{container}: one of {', '.join(names)} is not set")
    return [values[name] for name in names]


def message_api():
    """The message API as ai-core uses it. Its address is loopback on the Docker host, so that host's name replaces it."""
    base, key = container_values(CORE_CONTAINER, "GANGOLF_API_URL", "GANGOLF_API_KEY")
    host = urllib.parse.urlsplit(os.environ.get("DOCKER_HOST", "")).hostname
    if host:
        base = re.sub(r"//(127\.0\.0\.1|localhost)(?=[:/]|$)", "//" + host, base)
    return Http(base.rstrip("/"), key)


def graph_api():
    return Http(GRAPH, *container_values(API_CONTAINER, "GANGOLF_DIVOID_TOKEN"))


def stored_messages(api, since="2020-01-01T00:00:00Z"):
    """Every stored message from `since` until now, oldest first."""
    until = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    query = {"from": since, "to": until, "sort": "time", "descending": "false", "count": "500"}
    rows, offset = [], None
    while True:
        params = {**query, **({} if offset is None else {"continue": offset})}
        status, raw = api.req("GET", "/v3/messages?" + urllib.parse.urlencode(params))
        if status != 200:
            raise SystemExit(f"message API -> {status}")
        page = json.loads(raw)
        rows += page["result"]
        offset = page.get("continue")
        if offset is None:
            if len(rows) != page["total"]:
                raise SystemExit("the stored messages changed while they were read; run again")
            return rows


def stamp_ms(value):
    """Milliseconds of an API time; a time without zone is UTC, as in ai-core."""
    match = re.fullmatch(r"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d+))?(Z|[+-]\d\d:\d\d)?", value)
    if not match:
        raise SystemExit("a stored message has a time that cannot be read")
    whole = datetime.fromisoformat(match[1] + ("+00:00" if match[3] in (None, "Z") else match[3]))
    return int(whole.timestamp()) * 1000 + int(((match[2] or "") + "000")[:3])


def chunk_kind(chunk):
    kind = chunk.get("type")
    return {"0": "text", "1": "emote"}.get(str(kind), str(kind).lower())


def text_of(message):
    return one_line("".join(chunk.get({"text": "data", "emote": "code"}.get(chunk_kind(chunk), ""), "")
                            for chunk in message["chunks"] or []))


def decode(messages, channel):
    """The channel's chat lines as ai-core reads them (internal/messages/events.go), and the replies Gangolf posted."""
    service, name = channel.split("/")
    rows = []
    for m in messages:
        user, source = m["user"], m.get("source")
        own = m.get("delivery") is not None and user["serviceId"] == BOT_AUTHOR
        heard = (m.get("delivery") is None and user["service"] == "Twitch" and re.fullmatch(r"[1-9][0-9]*", user["serviceId"])
                 and source and source.get("kind") == "twitch" and source.get("transport") in (None, "irc"))
        text = text_of(m)
        if (m["service"], m["channel"]) == (service, name) and (own or heard) and text:
            rows.append({"id": m["id"], "speaker": user["name"], "text": text, "own": own, "atMs": stamp_ms(m["time"]),
                         "uid": user["serviceId"]})
    return sorted(rows, key=lambda row: row["atMs"])


def freeze(rows):
    """Refs L00001.. and chat numbers, numbered exactly as in the meanings run, so its kept list still points at its lines."""
    lines, chat, last = [], -1, None
    for n, row in enumerate(rows, 1):
        if last is None or row["atMs"] - last > GAP_MS:
            chat += 1
        last = row["atMs"]
        lines.append({"ref": f"L{n:05d}", "id": str(row["id"]), "chat": chat, "atMs": row["atMs"], "own": row["own"],
                      "speaker": "GANGOLF" if row["own"] else row["speaker"], "uid": str(row.get("uid") or ""),
                      "text": row["text"]})
    return lines


def emote_codes(messages):
    """Emote codes from the stored chunks; the line text no longer tells them apart."""
    return sorted({code for m in messages for chunk in m.get("chunks") or [] if chunk_kind(chunk) == "emote"
                   for code in str(chunk.get("code") or "").split()})


def is_person(line):
    return not line["own"] and line["speaker"].casefold() not in BOTS and re.fullmatch(r"\d+", line["uid"]) is not None


def line_text(line):
    return f"{line['ref']} | {when(line['atMs'])} | {line['speaker']} | {one_line(line['text'])}"


def list_batches(lines, limit=LIST_LINES):
    out, current, used = [], [], 0
    for chat in sorted({l["chat"] for l in lines}):
        rows = [l for l in lines if l["chat"] == chat]
        for part, start in enumerate(range(0, len(rows), limit)):
            piece = rows[start:start + limit]
            if used and used + len(piece) > limit:
                out.append("\n".join(current) + "\n")
                current, used = [], 0
            current.append(f"=== chat {chat}" + (" (continued)" if part else "") + " ===")
            current += [line_text(l) for l in piece]
            used += len(piece)
    if current:
        out.append("\n".join(current) + "\n")
    return out


def fetch(args):
    if (private() / "frozen.json").exists():
        raise SystemExit("already fetched; the data is fixed (the lister's files point at these line ids)")
    messages = stored_messages(message_api())
    lines = freeze(decode(messages, args.channel))
    if not lines:
        raise SystemExit("no stored line of this channel")
    made = list_batches(lines)
    for n, text in enumerate(made, 1):
        write(f"in/list/batch-{n:02d}.txt", text)
    for folder in ("out/list", "out/reader"):
        (private() / folder).mkdir(parents=True, exist_ok=True)
    save("frozen.json", {"channel": args.channel, "lines": lines, "emotes": emote_codes(messages)})
    chats = lines[-1]["chat"] + 1
    print("lines", len(lines), "chats", chats, f"(0..{chats - 1})", "first two thirds: --up-to-chat", two_thirds(chats) - 1,
          "batches", len(made))


def names_in(name, sentence):
    return len(name) > 2 and re.search(r"(?<!\w)" + re.escape(name) + r"(?!\w)", sentence, re.IGNORECASE) is not None


def statements(rows, lines):
    """The lister's rows. Speaker, time and message ids come from the cited lines, never from the lister."""
    by_ref = {l["ref"]: l for l in lines}
    out, repeats, forgets, excluded, problems = {}, [], [], 0, []

    def cited(refs, what, one_person=True):
        if not isinstance(refs, list) or not refs or any(r not in by_ref for r in refs):
            problems.append(f"{what}: unknown line or no line")
        elif any(not is_person(by_ref[r]) for r in refs):
            problems.append(f"{what}: a line of Gangolf or a bot is never a source")
        elif one_person and len({by_ref[r]["uid"] for r in refs}) > 1:
            problems.append(f"{what}: lines of more than one person")
        else:
            return sorted(set(refs))
        return None

    for row in rows:
        kind = row.get("type")
        if kind == "statement":
            sid = row.get("id")
            refs = cited(row.get("lines"), sid)
            words = row.get("words")
            sentence = one_line(row.get("sentence") or "").rstrip(". ")
            if not sid or sid in out:
                problems.append(f"{sid}: duplicate or missing id")
            elif row.get("kind") not in KINDS:
                problems.append(f"{sid}: kind must be self or channel")
            elif not sentence or len(sentence) > SENTENCE_LIMIT - 40:
                problems.append(f"{sid}: sentence missing or longer than {SENTENCE_LIMIT - 40} characters")
            elif refs and row["kind"] == "self" and names_in(by_ref[refs[0]]["speaker"], sentence):
                problems.append(f"{sid}: a self sentence carries no name")
            elif (not isinstance(words, list) or not 1 <= len(words) <= 3
                  or not all(isinstance(w, str) and 0 < len(one_line(w)) <= 40 for w in words)):
                problems.append(f"{sid}: words must be 1 to 3 short look-up words")
            elif refs:
                corrects = row.get("corrects")
                if corrects and (corrects not in out or out[corrects]["uid"] != by_ref[refs[0]]["uid"]):
                    problems.append(f"{sid}: corrects an unknown statement or one of another person")
                    corrects = None
                out[sid] = {"id": sid, "kind": row["kind"], "sentence": sentence, "words": [one_line(w) for w in words],
                            "lines": refs, "uid": by_ref[refs[0]]["uid"], "corrects": corrects}
        elif kind == "repeat":
            refs = cited(row.get("lines"), f"repeat of {row.get('of')}")
            if row.get("of") not in out:
                problems.append(f"repeat of unknown {row.get('of')}")
            elif refs:
                if by_ref[refs[0]]["uid"] != out[row["of"]]["uid"]:
                    problems.append(f"repeat of {row['of']}: another person")
                else:
                    repeats.append({"of": row["of"], "lines": refs})
        elif kind == "forget":
            refs = cited(row.get("lines"), "forget")
            targets = row.get("of") or []
            if not isinstance(targets, list) or any(t not in out for t in targets):
                problems.append("forget: 'of' must be a list of known ids")
            elif refs:
                forgets.append({"of": targets, "lines": refs})
        elif kind == "excluded":
            if row.get("line") not in by_ref or row.get("topic") not in TOPICS or set(row) - {"type", "line", "topic"}:
                problems.append(f"excluded {row.get('line')}: line, topic or extra field")
            else:
                excluded += 1
        else:
            problems.append(f"unknown row type {kind}")
    return out, repeats, forgets, excluded, problems


def key_for(prefix, message_id, taken):
    base = prefix + re.sub(r"[^a-z0-9-]", "-", message_id.lower())
    key, n = base, 1
    while key in taken:
        n += 1
        key = f"{base}-{n}"
    taken.add(key)
    return key


def meaning_entries(meanings, lines):
    """The kept list of meanings (#45923). Its line refs are only trusted if time and speaker of the source line agree."""
    by_ref = {l["ref"]: l for l in lines}
    out = []
    for entry in meanings:
        cited = [by_ref.get(r) for r in entry["lines"]]
        if not cited or None in cited:
            raise SystemExit("kept meanings list points at unknown lines: the chats were numbered differently")
        newest = max(cited, key=lambda l: (l["atMs"], l["ref"]))
        if newest["atMs"] != entry["atMs"] or newest["uid"] != str(entry["uid"]):
            raise SystemExit("kept meanings list does not match its lines: the chats were numbered differently")
        if any(not is_person(l) for l in cited):
            raise SystemExit("kept meanings list cites a line of Gangolf or a bot")
        out.append({"type": "meaning", "term": one_line(entry["term"]), "sentence": one_line(entry["sentence"]).rstrip(". "),
                    "words": [one_line(entry["term"])], "lines": sorted(entry["lines"]), "uid": newest["uid"],
                    "ends": entry.get("ends")})
    return out


def give_keys(every, lines):
    by_ref = {l["ref"]: l for l in lines}
    taken = set()
    for e in sorted(every, key=lambda e: (min(e["lines"]), e.get("id", ""), e.get("term", ""))):
        first = min((by_ref[r] for r in e["lines"]), key=lambda l: (l["atMs"], l["ref"]))
        e["key"] = key_for("s-" if e["type"] == "statement" else "c-", first["id"], taken)
    return every


def entry_kind(entry):
    return {"fact": "channel"}.get(entry["type"], entry["type"])


def entries(lines, rows, meanings, cutoff):
    """(entries valid at the end of chat `cutoff`, {every key given: kind}).

    Keys come before filtering, so look and live keys agree."""
    by_ref = {l["ref"]: l for l in lines}
    found, repeats, forgets, _, problems = statements(rows, lines)
    if problems:
        raise SystemExit("\n".join(problems))
    every = [{**s, "type": "statement" if s["kind"] == "self" else "fact"} for s in found.values()]
    every += meaning_entries(meanings, lines)
    give_keys(every, lines)

    def known(refs):
        return all(by_ref[r]["chat"] <= cutoff for r in refs)

    end = max((l["atMs"] for l in lines if l["chat"] <= cutoff), default=0)
    gone = {e["corrects"] for e in every if e.get("corrects") and known(e["lines"])}
    gone |= {t for f in forgets if known(f["lines"]) for t in f["of"]}
    out = []
    for e in every:
        if not known(e["lines"]) or e.get("id") in gone:
            continue
        if e.get("ends") is not None and e["ends"] <= end:
            continue
        again = [r for r in repeats if r["of"] == e.get("id") and known(r["lines"])]
        said = [by_ref[ref] for ref in e["lines"] + [ref for r in again for ref in r["lines"]]]
        out.append({**e, "repeats": len(again), "atMs": max(l["atMs"] for l in said),
                    "messages": [l["id"] for l in sorted(said, key=lambda l: (l["atMs"], l["ref"]))]})
    return out, {e["key"]: entry_kind(e) for e in every}


def tokens(text, emotes):
    out = []
    for raw in text.split():
        token = raw if raw in emotes else raw.strip(EDGE)
        if token:
            out.append(token)
    return out


def is_filler(token):
    """A word that says nothing about a person, also stretched ("yeahhh", "offff"), and a bare number."""
    word = token.casefold().replace("’", "'")
    return word.isdigit() or any(form in FILLERS for form in (word, re.sub(r"(.)\1{2,}", r"\1", word),
                                                              re.sub(r"(.)\1{2,}", r"\1\1", word)))


def own_name(token):
    return token.casefold().lstrip("@") in OWN_NAMES


def items(line_tokens, emotes):
    """What one line counts for, each once: words, phrases of 2..4 words, and 'the whole line is one emote'."""
    found = {}
    for size in range(1, MAX_PHRASE + 1):
        for i in range(len(line_tokens) - size + 1):
            piece = line_tokens[i:i + size]
            if not any(own_name(t) for t in piece) and not all(t not in emotes and is_filler(t) for t in piece):
                found.setdefault(tuple(t.casefold() for t in piece), " ".join(piece))
    if len(line_tokens) == 1 and line_tokens[0] in emotes:
        found[(SINGLE,)] = SINGLE
    return found


def contains(longer, shorter):
    n = len(shorter)
    return len(longer) > n and any(longer[i:i + n] == shorter for i in range(len(longer) - n + 1))


def habit_key(uid, item):
    return "h-" + hashlib.sha256(f"{uid}\t{item}".encode()).hexdigest()[:12]


def habits(lines, emotes, cutoff):
    """{uid: habits, strongest first}. Commands (lines starting with "!"), Gangolf and bots are not counted at all.

    A longer phrase replaces the shorter ones it covers most uses of; otherwise the shorter one stays."""
    emotes = set(emotes)
    total, per_person, uses, chats, all_uses, shown = (collections.Counter(), collections.defaultdict(collections.Counter),
                                                       collections.Counter(), collections.defaultdict(set),
                                                       collections.Counter(), collections.defaultdict(collections.Counter))
    for line in lines:
        if line["chat"] > cutoff or not is_person(line) or line["text"].lstrip().startswith("!"):
            continue
        uid = line["uid"]
        total[uid] += 1
        for item, text in items(tokens(line["text"], emotes), emotes).items():
            per_person[uid][item] += 1
            all_uses[item] += 1
            chats[uid, item].add(line["chat"])
            shown[uid, item][text] += 1
    everyone = sum(total.values())
    out = {}
    for uid, counted in per_person.items():
        mine, others = total[uid], everyone - total[uid]
        if mine < MIN_LINES:
            continue
        good = {}
        for item, n in counted.items():
            rate, other = n / mine, (all_uses[item] - n) / others if others else 0.0
            if n >= MIN_USES and len(chats[uid, item]) >= MIN_CHATS and rate >= MIN_RATIO * other:
                good[item] = (rate, other, n)
        dead = set()
        for longer in sorted(good, key=lambda i: (-len(i), i)):
            inside = [s for s in good if contains(longer, s)]
            if longer in dead or not inside:
                continue
            covered = [s for s in inside if 2 * good[longer][2] > good[s][2]]
            if covered:
                dead.update(covered)
            else:
                dead.add(longer)
        ranked = sorted((i for i in good if i not in dead), key=lambda i: (-(good[i][0] - good[i][1]), -len(i), i))
        rows = []
        for item in ranked:
            rate, other, n = good[item]
            name = " ".join(item)
            written = shown[uid, item].most_common(1)[0][0]
            sentence = ("sends lines of just one emote more often than is usual here" if name == SINGLE
                        else f"writes {written} more often than is usual here")
            if len(sentence) <= SENTENCE_LIMIT:
                rows.append({"key": habit_key(uid, name), "item": written, "sentence": sentence, "lines": n, "of": mine,
                             "chats": len(chats[uid, item]), "rate": round(rate, 4), "others": round(other, 4)})
        if rows:
            out[uid] = rows
    return out


def clean(value):
    return one_line(value.replace("\t", " "))


def encoded_size(text):
    """Bytes of the text as a JSON string the way Go's encoding/json writes it, quotes included."""
    size = 2
    for char in text:
        if char in "\t\n\r\b\f\"\\":
            size += 2
        elif char in "<>&\u2028\u2029" or ord(char) < 0x20:
            size += 6
        else:
            size += len(char.encode("utf-8", "replace"))
    return size


def names_of(lines, cutoff):
    """{uid: names, newest first}, one spelling per name whatever the case."""
    seen = collections.defaultdict(dict)
    for line in sorted((l for l in lines if l["chat"] <= cutoff and is_person(l)), key=lambda l: (l["atMs"], l["ref"])):
        name = clean(line["speaker"])
        seen[line["uid"]].pop(name.casefold(), None)
        seen[line["uid"]][name.casefold()] = name
    return {uid: list(names.values())[::-1] for uid, names in seen.items()}


def unique_names(names):
    """A name two ids ever had is removed from both."""
    owners = collections.Counter(n.casefold() for ns in names.values() for n in ns)
    return {uid: [n for n in ns if owners[n.casefold()] == 1] for uid, ns in names.items()}


def channel_sentence(entry, speaker):
    """A channel entry stands alone and says who claims it."""
    sentence = clean(entry["sentence"])
    if entry["type"] == "meaning" and entry["term"].casefold() not in sentence.casefold():
        sentence = f"{clean(entry['term'])}: {sentence}"
    tail = f", says {speaker}"
    if len(sentence) + len(tail) <= SENTENCE_LIMIT:
        return sentence + tail, False
    room = SENTENCE_LIMIT - len(tail) - 1
    return sentence[:room].rsplit(" ", 1)[0].rstrip(",;: ") + "…" + tail, True


def render(service, channel, persons, channel_rows):
    rows = [["lookup-sheet", "1", service, channel]]
    for uid, names, person_habits, person_statements in persons:
        rows.append(["person", uid] + names)
        rows += [["habit", h["key"], h["sentence"]] for h in person_habits]
        rows += [["statement", s["key"], s["sentence"]] + s["words"] for s in person_statements]
    rows += [["channel", c["key"], c["sentence"]] + c["words"] for c in channel_rows]
    rows.append(["end", str(len(rows) - 1)])
    return "".join("\t".join(clean(field) for field in row) + "\n" for row in rows)


def build_entries(lines, emotes, rows, meanings, cutoff, channel):
    """Everything that may be stored. From here on nothing needs the chats, so they can be purged before a "forget that".

    `keys` names the kind of every key ever given, also of entries said after the cutoff or dropped later."""
    names = names_of(lines, cutoff)
    usable = unique_names(names)
    found, keys = entries(lines, rows, meanings, cutoff)
    counted = habits(lines, emotes, cutoff)
    for by_person in (habits(lines, emotes, lines[-1]["chat"]), counted):
        keys.update({h["key"]: "habit" for hs in by_person.values() for h in hs})
    persons = {}
    for uid in names:
        own = sorted((e for e in found if e["type"] == "statement" and e["uid"] == uid),
                     key=lambda e: (-e["repeats"], -e["atMs"], e["key"]))
        if own or uid in counted:
            persons[uid] = {"names": names[uid], "usable": usable[uid], "habits": counted.get(uid, [])[:CANDIDATE_HABITS],
                            "statements": own}
    general = sorted(({**e, "speaker": names[e["uid"]][0]} for e in found if e["type"] != "statement"),
                     key=lambda e: (e["type"] != "meaning", -e["atMs"], e["key"]))
    return {"channel": channel, "upToChat": cutoff, "lastChat": lines[-1]["chat"], "keys": keys,
            "namesShared": sum(len(names[u]) - len(usable[u]) for u in names), "persons": persons, "general": general}


def reader_rows(built):
    """{key: (kind, id, row)} of every entry. The row shows all text a page or the sheet takes from the entry and its person,
    and the id covers the row, so a verdict never holds for a changed entry."""
    out = {}

    def add(entry, kind, names):
        words = dict.fromkeys(entry.get("words", []) + [entry[field] for field in ("term", "item") if field in entry])
        text = " | ".join([kind, ", ".join(map(clean, names)), clean(entry["sentence"]), *map(clean, words)])
        mark = f"{entry['key']}.{hashlib.sha256(text.encode()).hexdigest()[:8]}"
        out[entry["key"]] = (kind, mark, f"{mark} | {text}")

    for person in built["persons"].values():
        names = dict.fromkeys(person["names"] + person["usable"])
        for entry in person["habits"]:
            add(entry, "habit", names)
        for entry in person["statements"]:
            add(entry, "statement", names)
    for entry in built["general"]:
        add(entry, entry_kind(entry), [entry["speaker"]])
    return out


def verdicts():
    """{reader id: drop}. Two rows for one entry: drop wins."""
    out = {}
    for row in jsonl("out/reader"):
        if set(row) != {"entry", "drop"} or not isinstance(row["entry"], str) or not isinstance(row["drop"], bool):
            raise SystemExit("reader rows are exactly {\"entry\": ..., \"drop\": true|false}")
        out[row["entry"]] = out.get(row["entry"], False) or row["drop"]
    return out


def without(built, dropped):
    keep = lambda rows: [e for e in rows if e["key"] not in dropped]
    return {**built, "general": keep(built["general"]),
            "persons": {uid: {**p, "habits": keep(p["habits"]), "statements": keep(p["statements"])}
                        for uid, p in built["persons"].items()}}


def drop_keys(built):
    """The keys of drop.txt. One that names nothing stops everything: a "forget that" must not look done."""
    path = private() / "drop.txt"
    rows = path.read_text(encoding="utf-8").split("\n") if path.exists() else []
    wrong = [n for n, row in enumerate(rows, 1) if row.strip() and row.strip() not in built["keys"]]
    if wrong:
        raise SystemExit(f"drop.txt: no entry or habit has the key on line(s) {wrong}; nothing was done")
    return {row.strip() for row in rows if row.strip()}


def judged(built):
    """(entries that stay, counts). Refuses a build the reader has not covered entry by entry."""
    rows, said = reader_rows(built), verdicts()
    missing = sum(mark not in said for _, mark, _ in rows.values())
    if missing:
        raise SystemExit(f"{missing} of {len(rows)} entries have no verdict of the reader: run reader and have them read")
    by_reader = {key for key, (_, mark, _) in rows.items() if said[mark]}
    by_hand = drop_keys(built)
    kinds = collections.Counter(rows[key][0] for key in by_reader)
    counts = {"entries read": len(rows), "dropped by the reader": len(by_reader),
              **{f"  {kind}": kinds[kind] for kind in ("statement", "meaning", "channel", "habit")},
              "keys dropped by hand": len(by_hand)}
    return without(built, by_reader | by_hand), counts


def sheet_and_pages(built):
    """(sheet text, pages {name: {"type", "body"}}, counts) of the entries that stay."""
    where, everyone, general = built["channel"], built["persons"], built["general"]
    truncated, channel_rows = 0, []
    for e in general:
        sentence, cut = channel_sentence(e, e["speaker"])
        truncated += cut
        channel_rows.append({"key": e["key"], "sentence": sentence, "words": e["words"][:3]})
    left_off = set()

    def sheet():
        persons = []
        for uid in sorted(everyone, key=lambda u: (len(u), u)):
            p = everyone[uid]
            hs, ss = p["habits"][:SHEET_HABITS], [s for s in p["statements"] if s["key"] not in left_off]
            if p["usable"] and (hs or ss):
                persons.append((uid, p["usable"], hs, ss))
        return render(*where.split("/"), persons, channel_rows), persons

    text, persons = sheet()
    once = sorted((s for p in persons for s in p[3] if s["repeats"] == 0), key=lambda e: (e["atMs"], e["key"]))
    while encoded_size(text) > SHEET_LIMIT:
        if not once:
            raise SystemExit(f"sheet is {encoded_size(text)} bytes and nothing said once is left to leave off")
        left_off.add(once.pop(0)["key"])
        text, persons = sheet()

    def source(e, speaker):
        return (f"- [{e['key']}] {e['sentence']}\n  look-up: {', '.join(e['words'])}; said by {speaker} ({e['uid']}), "
                f"last {when(e['atMs'])} UTC; repeats: {e['repeats']}; messages: {', '.join(e['messages'])}\n")

    pages = {}
    for uid, p in sorted(everyone.items()):
        if not p["habits"] and not p["statements"]:
            continue
        body = f"# {where} person {uid}\n\nNames seen, newest first: {', '.join(p['names'])}\n\n## Habits\n\n"
        body += "".join(f"- [{h['key']}] {h['sentence']}\n  counted: {h['item']}; {h['lines']} of {h['of']} lines "
                        f"in {h['chats']} chats; rate {h['rate']:.1%}, others {h['others']:.1%}\n" for h in p["habits"][:PAGE_HABITS])
        body += "\n## Statements\n\n" + "".join(source(e, p["names"][0]) for e in p["statements"])
        pages[f"person/{uid}"] = {"type": "person-page", "body": body}
    facts = "".join(source(e, e["speaker"]) for e in general)
    body = f"# {where} channel\n\n## Meanings and facts\n\n{facts}"
    pages["channel"] = {"type": "channel-page", "body": body}
    counts = {"persons on sheet": len(persons), "habits on sheet": sum(len(p[2]) for p in persons),
              "statements on sheet": sum(len(p[3]) for p in persons), "channel entries": len(channel_rows),
              "statements left off for size": len(left_off), "channel sentences shortened": truncated,
              "person pages": len(pages) - 1, "names removed as shared": built["namesShared"],
              "bytes encoded": encoded_size(text)}
    return text, pages, counts


def show(counts):
    for name, value in counts.items():
        print(name, value)


def build(args):
    frozen = load("frozen.json")
    lines, last = frozen["lines"], frozen["lines"][-1]["chat"]
    cutoff = last if args.up_to_chat is None else args.up_to_chat
    meanings = json.loads(Path(args.meanings).read_text(encoding="utf-8"))
    built = build_entries(lines, frozen["emotes"], jsonl("out/list"), meanings, cutoff, frozen["channel"])
    built["meanings"] = str(Path(args.meanings).resolve())
    save("build/entries.json", built)
    kinds = collections.Counter(kind for kind, _, _ in reader_rows(built).values())
    print("up to chat", cutoff, "of", last)
    show({"entries to read": sum(kinds.values()), **{f"  {kind}": n for kind, n in sorted(kinds.items())}})


def reader(args):
    """A part gets a number that no answer has, so a later round never overwrites the verdicts of an earlier one."""
    said = verdicts()
    rows = [row for _, mark, row in reader_rows(load("build/entries.json")).values() if mark not in said]
    folder, answers = private() / "in" / "reader", private() / "out" / "reader"
    if folder.exists():
        shutil.rmtree(folder)
    free = (n for n in itertools.count(1) if not (answers / f"part-{n:02d}.jsonl").exists())
    parts = [rows[i:i + READER_ENTRIES] for i in range(0, len(rows), READER_ENTRIES)]
    for piece, n in zip(parts, free):
        write(f"in/reader/part-{n:02d}.txt", "".join(row + "\n" for row in piece))
    answers.mkdir(parents=True, exist_ok=True)
    print("entries to read", len(rows), "parts", len(parts))


def apply(args):
    kept, counts = judged(load("build/entries.json"))
    text, pages, more = sheet_and_pages(kept)
    write("build/sheet.txt", text)
    save("build/pages.json", pages)
    show({**counts, **more})


def forget_meanings(built, dropped):
    """Take dropped meanings out of the kept list too; a later build would list them again."""
    def same(e):
        return one_line(e["term"]), one_line(e["sentence"]).rstrip(". "), sorted(e["lines"])

    gone = [same(e) for e in built["general"] if e["type"] == "meaning" and e["key"] in dropped]
    if not gone:
        return
    path = Path(built["meanings"])
    if not path.is_file():
        raise SystemExit("a dropped meaning is in the kept list, which is not where build read it; nothing was purged")
    kept = [e for e in json.loads(path.read_text(encoding="utf-8")) if same(e) not in gone]
    replace_file(path, json.dumps(kept, ensure_ascii=False, indent=1))


def purge(args):
    """What stays: the entries that may be stored, the verdicts (ids only), drop.txt."""
    folder = private()
    path = folder / "build" / "entries.json"
    gone = [folder / "frozen.json", folder / "forget.txt", folder / "in", *folder.rglob("*.tmp")]
    if path.exists():
        built = load("build/entries.json")
        said = verdicts()
        dropped = {key for key, (_, mark, _) in reader_rows(built).items() if said.get(mark)} | drop_keys(built)
        forget_meanings(built, dropped)
        save("build/entries.json", without(built, dropped))
        gone += [folder / "out" / "list", folder / "build" / "sheet.txt", folder / "build" / "pages.json"]
    else:
        print("nothing is built yet: the lister's files stay")
    files = 0
    for item in gone:
        if item.is_dir():
            files += sum(p.is_file() for p in item.rglob("*"))
            shutil.rmtree(item)
        elif item.exists():
            files += 1
            item.unlink()
    print("files deleted", files)


class Graph:
    """The few DiVoid calls needed."""

    def __init__(self, http):
        self.http = http

    def call(self, method, path, body=None, ctype=None):
        status, raw = self.http.req(method, path, body, ctype)
        if status not in (200, 201, 204):
            raise SystemExit(f"DiVoid {method} {path.split('?')[0]} -> {status}")
        return raw

    def listing(self, **query):
        rows, offset = [], None
        while True:
            params = {**query, "count": 500, "fields": "id,type,name", **({} if offset is None else {"continue": offset})}
            page = json.loads(self.call("GET", "/nodes?" + urllib.parse.urlencode(params)))
            rows += page["result"]
            offset = page.get("continue")
            if offset is None:
                return rows

    def one(self, name, kind):
        rows = [r for r in self.listing(name=name) if r["name"] == name]
        if len(rows) > 1:
            raise SystemExit(f"{len(rows)} nodes named like the {kind}: ids {[r['id'] for r in rows]}")
        if rows and rows[0]["type"] != kind:
            raise SystemExit(f"node {rows[0]['id']} has the name of a {kind} but type {rows[0]['type']}")
        return rows[0]["id"] if rows else None

    def ensure(self, name, kind, access, anchor=None):
        """The node's id. Linking again changes nothing, and repairs a link lost when an earlier run broke off."""
        node = self.one(name, kind)
        if node is None:
            body = {"type": kind, "name": name, "access": access, "skipEmbedding": True}
            node = json.loads(self.call("POST", "/nodes", json.dumps(body).encode(), "application/json"))["id"]
        if anchor is not None:
            self.call("POST", f"/nodes/{anchor}/links", json.dumps(node).encode(), "application/json")
        return node

    def put(self, node, text, ctype):
        status, raw = self.http.req("GET", f"/nodes/{node}/content")
        if status == 200 and raw == text.encode():
            return False
        self.call("POST", f"/nodes/{node}/content", text.encode(), ctype)
        if self.call("GET", f"/nodes/{node}/content") != text.encode():
            raise SystemExit(f"node {node}: content read back differs")
        return True


def two_thirds(chats):
    """How many chats, from the first, the look may know."""
    return chats * 2 // 3


def publish_data(graph, built, look):
    """Pages first, the sheet last. A look build writes nodes of its own and touches no other.

    A live publish empties every other page and sheet linked to the channel's anchor, whatever its name: a page whose entries
    are all gone, a renamed one, and what is left of a look. Otherwise a forgotten entry would stay stored there."""
    if built["upToChat"] < built["lastChat"] and not look:
        raise SystemExit("this build stops before the last chat: publish it with --look, or build again without --up-to-chat")
    if look and built["upToChat"] >= two_thirds(built["lastChat"] + 1):
        raise SystemExit(f"the look takes a build of the first two thirds only: build with --up-to-chat "
                         f"{two_thirds(built['lastChat'] + 1) - 1} or less")
    kept, counts = judged(built)
    sheet, pages, _ = sheet_and_pages(kept)
    where = built["channel"]
    suffix = " - look" if look else ""
    anchor_name, sheet_name = f"Lookup anchor {where}", f"Lookup sheet {where}{suffix}"
    if graph.one(anchor_name, "lookup-anchor") is None and graph.one(sheet_name, "lookup-sheet") is not None:
        raise SystemExit("the channel's sheet exists but its anchor does not: was the anchor renamed? Nothing was written")
    anchor = graph.ensure(anchor_name, "lookup-anchor", 0)
    changed, written = 0, set()
    for name, page in pages.items():
        node = graph.ensure(f"{where}/{name}{suffix}", page["type"], 0, anchor)
        changed += graph.put(node, page["body"], PAGE_TYPE)
        written.add(node)
    if look:
        others = [graph.one(f"{where}/person/{uid}{suffix}", "person-page")
                  for uid in built["persons"] if f"person/{uid}" not in pages]
    else:
        written.add(graph.one(sheet_name, "lookup-sheet"))
        others = [row["id"] for row in graph.listing(linkedto=anchor) if row["type"] in STORES]
    emptied = sum(graph.put(node, "Nothing is stored.\n", PAGE_TYPE) for node in others
                  if node is not None and node not in written)
    node = graph.ensure(sheet_name, "lookup-sheet", 1, anchor)
    sheet_changed = graph.put(node, sheet, "text/plain; charset=utf-8")
    return {**counts, "anchor": anchor, "sheet": node, "pages": len(pages), "pages changed": changed,
            "other nodes emptied": emptied, "sheet changed": sheet_changed}


def publish(args):
    built = load("build/entries.json")
    print("build up to chat", built["upToChat"], "of", built["lastChat"])
    show(publish_data(Graph(graph_api()), built, args.look))


def check(args):
    found, repeats, forgets, excluded, problems = statements(jsonl("out/list"), load("frozen.json")["lines"])
    print("statements", len(found), "repeats", len(repeats), "corrections", sum(bool(s["corrects"]) for s in found.values()),
          "forget requests", len(forgets), "lines left out", excluded, "problems", len(problems))
    if problems:
        raise SystemExit("\n".join(problems))


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest="command", required=True)
    actions = {"fetch": fetch, "check": check, "build": build, "reader": reader, "apply": apply, "publish": publish,
               "purge": purge}
    subs = {name: commands.add_parser(name) for name in actions}
    subs["fetch"].add_argument("--channel", default=CHANNEL, help="service/channel")
    subs["build"].add_argument("--up-to-chat", type=int, help="last chat (from 0) that may be used; default all")
    subs["build"].add_argument("--meanings", required=True, help="the kept list of meanings, a private JSON file")
    subs["publish"].add_argument("--look", action="store_true", help="write the separate look nodes")
    args = parser.parse_args(argv)
    actions[args.command](args)


if __name__ == "__main__":
    main()
