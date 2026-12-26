"""Tests on invented data and a fake HTTP server; no credentials, containers or production service."""
import contextlib
import hashlib
import io
import json
import os
import tempfile
import threading
import unittest
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest.mock import patch

import lookup_sheet as lookup

HOUR = 3600_000
HERE = Path(__file__).resolve().parent
FIXTURE = HERE.parents[1] / "ai-core/internal/lookup/testdata/sheet-example.tsv"


class Chat:
    """Invented lines, said in chat order as decode() returns them. say() returns the line ref."""

    def __init__(self):
        self.rows = []

    def say(self, chat, uid, name, text, mid=None, own=False):
        n = len(self.rows) + 1
        self.rows.append({"id": str(mid or 700000 + n), "speaker": name, "text": text, "own": own,
                          "atMs": 1_700_000_000_000 + chat * 2 * HOUR + n * 1000, "uid": uid})
        return f"L{n:05d}"

    def lines(self):
        assert [r["atMs"] // HOUR for r in self.rows] == sorted(r["atMs"] // HOUR for r in self.rows)
        return lookup.freeze(self.rows)


def example():
    """Invented input whose sheet is the example of #45932 section 5.3."""
    c = Chat()
    c.say(0, "5001", "KettleOld", "evening all")
    c.say(0, "5002", "OldFox", "hello there")
    c.say(0, "5003", "OldFox", "good evening")
    fnorp = c.say(0, "5003", "RedFox", "FNORP turns the lights green", mid=879002)
    for chat in range(3):
        for i in range(20):
            c.say(chat, "5001", "MossyKettle", f"zorpHi w{chat}{i}" if i < 2 else f"word{chat}x{i}")
            c.say(chat, "5004", "Other", f"talk{chat}y{i}")
    snails = c.say(2, "5001", "MossyKettle", "clockwork snails are great", mid=880121)
    fox = c.say(2, "5002", "OldFox", "I collect stamps", mid=880300)
    accordion = c.say(2, "5003", "RedFox", "learning the vellophone", mid=880450)

    def statement(sid, ref, sentence, *words):
        return {"type": "statement", "id": sid, "lines": [ref], "kind": "self", "sentence": sentence, "words": list(words)}

    rows = [statement("B01-001", snails, "says he breeds clockwork snails.", "clockwork snails"),
            statement("B01-002", fox, "says they collect stamps", "stamps"),
            statement("B01-003", accordion, "says she is learning the vellophone", "vellophone", "squonkbox")]
    lines = c.lines()
    line = lines[int(fnorp[1:]) - 1]
    meanings = [{"term": "FNORP", "sentence": "FNORP turns the lights green.", "lines": [fnorp],
                 "uid": "5003", "atMs": line["atMs"], "ends": None}]
    return c, lines, rows, meanings


def judge(built, drop=()):
    """The reader's file: a verdict on every entry, `drop` by key."""
    return "".join(json.dumps({"entry": mark, "drop": key in drop}) + "\n"
                   for key, (_, mark, _) in lookup.reader_rows(built).items())


def bodies(pages):
    return "".join(page["body"] for page in pages.values())


def build(lines, rows, meanings, emotes=("zorpHi",), cutoff=99, drop=()):
    built = lookup.build_entries(lines, emotes, rows, meanings, cutoff, "Twitch/100200300")
    return lookup.sheet_and_pages(lookup.without(built, set(drop)))


def habit_chat(chats, others_use=0):
    c = Chat()
    for i in range(60):
        chat = i * chats // 60
        c.say(chat, "1", "A", "zorp" if i % 5 == 0 else f"a{i}")
        c.say(chat, "2", "B", "zorp" if i < others_use else f"b{i}")
    return c.lines()


class Sheet(unittest.TestCase):
    def test_sheet_matches_example(self):
        _, lines, rows, meanings = example()
        text, pages, counts = build(lines, rows, meanings)
        self.assertEqual(text, FIXTURE.read_text())
        self.assertIn("h-" + hashlib.sha256(b"5001\tzorphi").hexdigest()[:12], text)
        self.assertIn("person/5002", pages)
        self.assertEqual(counts["statements left off for size"], 0)

    def test_up_to_chat_knows_nothing_later(self):
        c, lines, rows, meanings = example()
        text, pages, _ = build(lines, rows, meanings, cutoff=1)
        self.assertNotIn("statement\t", text)
        self.assertNotIn("habit\t", text)
        self.assertIn("channel\tc-879002\t", text)
        self.assertNotIn("clockwork", bodies(pages))

    def test_dropped_entries_are_gone_and_the_next_habit_moves_up(self):
        _, lines, rows, meanings = example()
        habit = lookup.habits(lines, ["zorpHi"], 99)["5001"][0]["key"]
        text, pages, _ = build(lines, rows, meanings, drop=(habit, "s-880121", "c-879002"))
        for word in ("zorpHi", "clockwork", "FNORP"):
            self.assertNotIn(word, text + bodies(pages))
        c = Chat()
        for i in range(150):
            c.say(i // 50, "1", "Ada", f"{('zorp', 'glim', 'vask', 'plon', 'drub')[i % 5]} a{i}")
            c.say(i // 50, "2", "Bo", f"b{i}")
        names = [h["item"] for h in lookup.habits(c.lines(), [], 9)["1"]]
        self.assertEqual(len(names), 5)
        first = lookup.habits(c.lines(), [], 9)["1"][0]["key"]
        text, pages, _ = build(c.lines(), [], [], drop=(first,))
        self.assertEqual([names[0] in pages["person/1"]["body"], names[1] in text, names[2] in text, names[3] in pages["person/1"]["body"],
                          names[4] in pages["person/1"]["body"]], [False, True, True, True, False])

    def test_size_cap_leaves_off_the_oldest_said_once_but_keeps_what_was_repeated(self):
        c = Chat()
        refs = [c.say(0, "1", "A", "x") for _ in range(300)]
        rows = [{"type": "statement", "id": f"B{i}", "lines": [r], "kind": "self", "sentence": "says <" + "y" * 100,
                 "words": ["w"]} for i, r in enumerate(refs)]
        rows.append({"type": "repeat", "of": "B0", "lines": [c.say(0, "1", "A", "x")]})
        text, pages, counts = build(c.lines(), rows, [])
        self.assertLessEqual(lookup.encoded_size(text), lookup.SHEET_LIMIT)
        self.assertGreater(counts["statements left off for size"], 0)
        self.assertIn("s-700001\t", text)
        self.assertNotIn("s-700002\t", text)
        self.assertIn("s-700002]", pages["person/1"]["body"])

    def test_encoded_size_is_gos(self):
        self.assertEqual(lookup.encoded_size('a\t\n"\\<>&é'), 2 + 1 + 4 * 2 + 3 * 6 + 2)


class Habits(unittest.TestCase):
    def test_habit_needs_three_chats(self):
        self.assertEqual(lookup.habits(habit_chat(2), [], 9), {})
        self.assertEqual([h["item"] for h in lookup.habits(habit_chat(3), [], 9)["1"]], ["zorp"])

    def test_common_word_is_no_habit(self):
        self.assertEqual(lookup.habits(habit_chat(3, others_use=12), [], 9), {})

    def test_fifty_lines_commands_and_own_name(self):
        c = Chat()
        for i in range(60):
            c.say(i // 20, "1", "A", "!zap now" if i % 2 else "gangolf")
            c.say(i // 20, "2", "B", f"b{i}")
        self.assertEqual(lookup.habits(c.lines(), [], 9), {})

    def test_longer_phrase_covers_shorter_and_single_emote(self):
        c = Chat()
        for i in range(60):
            c.say(i // 20, "1", "A", ("beg wan", "Kappa", f"a{i}")[i % 3])
            c.say(i // 20, "2", "B", f"b{i}")
        items = [h["item"] for h in lookup.habits(c.lines(), ["Kappa"], 9)["1"]]
        self.assertIn("beg wan", items)
        self.assertNotIn("beg", items)
        self.assertIn("single-emote", items)


class Fillers(unittest.TestCase):
    def items(self, word, emotes=()):
        c = Chat()
        for i in range(60):
            c.say(i // 20, "1", "A", word if i % 3 == 0 else f"a{i}x")
            c.say(i // 20, "2", "B", f"b{i}x")
        return [h["item"] for h in lookup.habits(c.lines(), emotes, 9).get("1", [])]

    def test_filler_words_and_phrases_are_no_habits(self):
        for word in ("yeah", "Yeahhh", "soooo", "offff", "wellll", "lol", "i think that", "I don’t know", "kind of", "100"):
            with self.subTest(word=word):
                self.assertEqual(self.items(word), [])

    def test_a_filler_in_a_phrase_or_as_an_emote_code_still_counts(self):
        self.assertEqual(self.items("the glimmer"), ["the glimmer"])
        self.assertEqual(self.items("LOL", ["LOL"]), ["LOL", "single-emote"])


class Thresholds(unittest.TestCase):
    def said(self, mine, uses, other_uses=0, others=60, word="zorp"):
        """Person 1 writes `mine` lines, `uses` of them the word; person 2 writes `others` lines; three chats."""
        c = Chat()
        for chat in range(3):
            for i in range(chat, mine, 3):
                c.say(chat, "1", "A", word if i < uses else f"a{i}")
            for i in range(chat, others, 3):
                c.say(chat, "2", "B", word if i < other_uses else f"b{i}")
        return lookup.habits(c.lines(), ["Kappa"], 9).get("1", [])

    def test_fifty_lines(self):
        self.assertEqual(self.said(49, 10), [])
        self.assertEqual(len(self.said(50, 10)), 1)

    def test_five_uses(self):
        self.assertEqual(self.said(60, 4), [])
        self.assertEqual(len(self.said(60, 5)), 1)

    def test_twice_the_rate_of_the_others(self):
        self.assertEqual(len(self.said(60, 12, other_uses=6)), 1)
        self.assertEqual(self.said(60, 12, other_uses=7), [])

    def test_habit_sentence_is_true_at_the_threshold(self):
        for word, sentences in (("zorp", ["writes zorp more often than is usual here"]),
                                ("Kappa", ["sends lines of just one emote more often than is usual here",
                                           "writes Kappa more often than is usual here"])):
            found = self.said(60, 12, other_uses=6, word=word)
            self.assertEqual(sorted(h["sentence"] for h in found), sentences)
            self.assertTrue(all(h["rate"] == 2 * h["others"] > 0 for h in found))


class Order(unittest.TestCase):
    def test_most_repeated_first_then_newest(self):
        c = Chat()
        old, new = c.say(0, "1", "Ada", "x"), c.say(0, "1", "Ada", "y")
        rows = [{"type": "statement", "id": i, "lines": [r], "kind": "self", "sentence": f"says {i}", "words": [i]}
                for i, r in (("old", old), ("new", new))]
        order = lambda: [l.split("\t")[2] for l in build(c.lines(), rows, [])[0].split("\n") if l.startswith("statement")]
        self.assertEqual(order(), ["says new", "says old"])
        rows.append({"type": "repeat", "of": "old", "lines": [c.say(0, "1", "Ada", "x")]})
        rows.append({"type": "repeat", "of": "old", "lines": [c.say(0, "1", "Ada", "x")]})
        rows.append({"type": "repeat", "of": "new", "lines": [c.say(0, "1", "Ada", "y")]})
        self.assertEqual(order(), ["says old", "says new"])


class Statements(unittest.TestCase):
    def row(self, sid, ref, **more):
        return {"type": "statement", "id": sid, "lines": [ref], "kind": "self", "sentence": f"says {sid}", "words": [sid],
                **more}

    def test_own_lines_are_no_source(self):
        c = Chat()
        own = c.say(0, "GangolfBot", "GangolfBot", "I like tea", own=True)
        bot = c.say(0, "9", "Nightbot", "follow us")
        for ref in (own, bot):
            *_, problems = lookup.statements([self.row("B1", ref)], c.lines())
            self.assertEqual(len(problems), 1)
            with self.assertRaises(SystemExit):
                lookup.entries(c.lines(), [self.row("B1", ref)], [], 9)

    def test_forget_and_correction(self):
        c = Chat()
        a, b = c.say(0, "1", "A", "x"), c.say(0, "1", "A", "y")
        new, forget = c.say(1, "1", "A", "z"), c.say(2, "1", "A", "forget")
        rows = [self.row("old", a), self.row("other", b), self.row("new", new, corrects="old"),
                {"type": "forget", "of": ["other"], "lines": [forget]}]
        alive = lambda cutoff: {e["id"] for e in lookup.entries(c.lines(), rows, [], cutoff)[0]}
        self.assertEqual(alive(0), {"old", "other"})
        self.assertEqual(alive(1), {"new", "other"})
        self.assertEqual(alive(2), {"new"})

    def test_meaning_from_other_numbering_is_refused(self):
        _, lines, _, meanings = example()
        meanings[0]["atMs"] += 1
        with self.assertRaises(SystemExit):
            lookup.entries(lines, [], meanings, 9)


class Fake(BaseHTTPRequestHandler):
    """DiVoid's nodes, and the message API with two rows a page."""

    def log_message(self, *args):
        pass

    def reply(self, status, body=b""):
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        s, url = self.server, urllib.parse.urlparse(self.path)
        query = dict(urllib.parse.parse_qsl(url.query))
        parts = url.path.strip("/").split("/")
        if parts == ["v3", "messages"]:
            start = int(query.get("continue", 0))
            rows = [m for m in s.messages if m["time"][:19] >= query["from"][:19]]
            after = start + 2 if start + 2 < len(rows) else None
            return self.reply(200, json.dumps({"result": rows[start:start + 2], "total": len(rows) + s.changed,
                                               "continue": after}).encode())
        if len(parts) == 3:
            body = s.content.get(int(parts[1]))
            return self.reply(404) if body is None else self.reply(200, body)
        rows = [{"id": i, **{k: n[k] for k in ("type", "name")}} for i, n in s.nodes.items()
                if ("name" not in query or n["name"] == query["name"])
                and ("linkedto" not in query or frozenset((i, int(query["linkedto"]))) in s.links)]
        self.reply(200, json.dumps({"result": rows}).encode())

    def do_POST(self):
        s, parts = self.server, self.path.strip("/").split("/")
        body = self.rfile.read(int(self.headers["Content-Length"]))
        if parts == ["nodes"]:
            node = 100 + len(s.nodes)
            s.nodes[node] = json.loads(body)
            return self.reply(200, json.dumps({"id": node}).encode())
        if parts[2] == "links":
            s.links.add(frozenset((int(parts[1]), json.loads(body))))
        else:
            s.content[int(parts[1])] = body
            s.writes.append(int(parts[1]))
        self.reply(200)


def stored(chat):
    """The invented lines as the message API returns them."""
    out = []
    for r in chat.rows:
        at = lookup.when(r["atMs"]).replace(" ", "T") + f".{r['atMs'] % 1000:03d}000001Z"
        chunks = [{"type": 1, "code": "zorpHi"}, {"type": 0, "data": r["text"][6:]}] if r["text"].startswith("zorpHi") else [
            {"type": 0, "data": r["text"]}]
        out.append({"id": r["id"], "service": "Twitch", "channel": "100200300", "time": at, "chunks": chunks,
                    "user": {"service": "Twitch", "serviceId": r["uid"], "name": r["speaker"]},
                    **({"delivery": {"state": "submitted"}} if r["own"]
                       else {"source": {"kind": "twitch", "transport": "irc"}})})
    return out


class Rig(unittest.TestCase):
    """A private folder and a fake server behind both APIs."""

    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Fake)
        self.server.nodes, self.server.links, self.server.content, self.server.writes = {}, set(), {}, []
        self.server.messages, self.server.changed = [], 0
        threading.Thread(target=self.server.serve_forever, args=(0.01,), daemon=True).start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.work = Path(folder.name)
        api = lookup.Http(f"http://127.0.0.1:{self.server.server_port}", "fake")
        for change in (patch.dict(os.environ, GANGOLF_LOOKUP_DIR=folder.name),
                       patch.object(lookup, "graph_api", lambda: api), patch.object(lookup, "message_api", lambda: api)):
            change.start()
            self.addCleanup(change.stop)

    def run_command(self, *argv):
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            lookup.main(list(argv))
        return out.getvalue()

    def node(self, name):
        found = [i for i, n in self.server.nodes.items() if n["name"] == name]
        self.assertEqual(len(found), 1, name)
        return found[0]

    def listed(self):
        """Everything up to the lister's files. Returns the arguments of build and what was printed."""
        chat, _, rows, meanings = example()
        self.server.messages = stored(chat)
        lookup.write("meanings.json", json.dumps(meanings))
        printed = self.run_command("fetch", "--channel", "Twitch/100200300")
        lookup.write("out/list/batch-01.jsonl", "".join(json.dumps(r) + "\n" for r in rows))
        return ("build", "--meanings", str(self.work / "meanings.json")), printed + self.run_command("check")

    def read(self, drop=()):
        lookup.write("out/reader/part-01.jsonl", judge(lookup.load("build/entries.json"), drop))


class WholeRun(Rig):
    def test_build_read_publish_and_rebuild(self):
        build_args, printed = self.listed()
        printed += self.run_command(*build_args) + self.run_command("reader")
        self.assertIn("entries to read 5", printed)
        rows = (self.work / "in/reader/part-01.txt").read_text().splitlines()
        self.assertEqual(sorted(r.split(" | ")[1] for r in rows), ["habit", "meaning"] + ["statement"] * 3)
        self.read()
        printed += self.run_command("apply") + self.run_command("publish")
        sheet = self.node("Lookup sheet Twitch/100200300")
        self.assertEqual(self.server.content[sheet], FIXTURE.read_bytes())
        self.assertEqual((self.work / "build/sheet.txt").read_bytes(), FIXTURE.read_bytes())
        self.assertEqual(self.server.writes[-1], sheet)
        self.assertTrue(all(n["skipEmbedding"] for n in self.server.nodes.values()))
        for word in ("clockwork", "MossyKettle", "vellophone", "zorpHi"):
            self.assertNotIn(word, printed)
        for path in self.work.rglob("*"):
            if path.is_file():
                self.assertEqual(path.stat().st_mode & 0o777, 0o600, path.name)
        access = {n["name"]: n["access"] for n in self.server.nodes.values()}
        self.assertEqual({name for name, value in access.items() if value}, {"Lookup sheet Twitch/100200300"})

        count, writes = len(self.server.nodes), len(self.server.writes)
        self.run_command("publish")
        self.assertEqual((len(self.server.nodes), len(self.server.writes)), (count, writes))

    def test_a_look_build_has_its_own_nodes(self):
        build_args, _ = self.listed()
        self.run_command(*build_args)
        self.read()
        self.run_command("publish")
        live = dict(self.server.content)
        with self.assertRaisesRegex(SystemExit, "first two thirds"):
            self.run_command("publish", "--look")
        self.run_command(*build_args, "--up-to-chat", "1")
        self.read()
        with self.assertRaisesRegex(SystemExit, "before the last chat"):
            self.run_command("publish")
        self.assertIn("build up to chat 1 of 2", self.run_command("publish", "--look"))
        self.assertEqual({i: self.server.content[i] for i in live}, live)
        self.assertNotEqual(self.node("Lookup sheet Twitch/100200300 - look"), self.node("Lookup sheet Twitch/100200300"))


class Reader(Rig):
    def setUp(self):
        super().setUp()
        self.build_args, _ = self.listed()
        self.run_command(*self.build_args)
        self.built = lookup.load("build/entries.json")

    def test_one_entry_without_a_verdict_stops_apply_and_publish(self):
        rows = judge(self.built).splitlines(True)
        for n in range(len(rows)):
            lookup.write("out/reader/part-01.jsonl", "".join(rows[:n] + rows[n + 1:]))
            for command in ("apply", "publish"):
                with self.subTest(n=n, command=command), self.assertRaisesRegex(SystemExit, "1 of 5 entries have no verdict"):
                    self.run_command(command)
        self.assertEqual((self.server.nodes, self.server.writes), ({}, []))
        self.assertFalse((self.work / "build/sheet.txt").exists())

    def test_a_verdict_does_not_hold_for_changed_text(self):
        self.read()
        path = self.work / "out/list/batch-01.jsonl"
        path.write_text(path.read_text().replace("they collect stamps", "they collect glorp stones"))
        self.run_command(*self.build_args)
        with self.assertRaisesRegex(SystemExit, "1 of 5 entries"):
            self.run_command("publish")
        self.assertIn("entries to read 1 parts 1", self.run_command("reader"))
        part = self.work / "in/reader/part-02.txt"
        self.assertIn("glorp", part.read_text())
        mark = part.read_text().split(" | ")[0]
        lookup.write("out/reader/part-02.jsonl", json.dumps({"entry": mark, "drop": False}) + "\n")
        self.run_command("publish")

    def test_dropped_entries_are_counted_and_not_published(self):
        keys = {kind: key for key, (kind, _, _) in lookup.reader_rows(self.built).items()}
        self.read(drop=(keys["habit"], keys["meaning"], "s-880450"))
        printed = self.run_command("publish")
        for row in ("entries read 5", "dropped by the reader 3", "  statement 1", "  meaning 1", "  channel 0", "  habit 1"):
            self.assertIn(row + "\n", printed)
        stored_text = b"".join(self.server.content.values())
        for word in (b"zorpHi", b"FNORP", b"vellophone"):
            self.assertNotIn(word, stored_text)
        self.assertIn(b"clockwork", stored_text)

    def test_drop_wins_and_other_rows_are_refused(self):
        mark = lookup.reader_rows(self.built)["s-880121"][1]
        lookup.write("out/reader/part-01.jsonl", judge(self.built, ("s-880121",)))
        lookup.write("out/reader/part-02.jsonl", json.dumps({"entry": mark, "drop": False}) + "\n")
        self.assertIn("dropped by the reader 1\n", self.run_command("apply"))
        for row in ({"entry": mark}, {"entry": mark, "drop": "no"}, {"entry": mark, "drop": True, "why": "x"}):
            lookup.write("out/reader/part-02.jsonl", json.dumps(row) + "\n")
            with self.assertRaisesRegex(SystemExit, "reader rows"):
                self.run_command("apply")


class EveryText(Rig):
    """Two persons, five habits, three look-up words, a term outside its sentence, a channel fact, an older name."""

    def setUp(self):
        super().setUp()
        c = Chat()
        c.say(0, "1", "AdaOld", "hey")
        for i in range(150):
            c.say(i // 50, "1", "Ada", f"{('zorp', 'glim', 'vask', 'plon', 'Kap')[i % 5]}" + (f" a{i}" if i % 5 < 4 else ""))
            c.say(i // 50, "2", "Bo", f"b{i}")
        own, fact, term = (c.say(2, "1", "Ada", "x"), c.say(2, "2", "Bo", "y"), c.say(2, "2", "Bo", "z"))
        lines = c.lines()
        rows = [{"type": "statement", "id": "B1", "lines": [own], "kind": "self", "sentence": "says she breeds snails",
                 "words": ["snails", "slime", "shells"]},
                {"type": "statement", "id": "B2", "lines": [fact], "kind": "channel", "sentence": "The lamp race is on",
                 "words": ["lamp race", "lampions"]}]
        meanings = [{"term": "FNORP", "sentence": "turns the lights green", "lines": [term], "uid": "2",
                     "atMs": lines[int(term[1:]) - 1]["atMs"], "ends": None}]
        self.built = lookup.build_entries(lines, ["Kap"], rows, meanings, 9, "Twitch/100200300")

    def texts(self, value, path=()):
        """Paths of every text in the entries and names; ids, numbers and times are no text."""
        if isinstance(value, str):
            return [path]
        inside = value.items() if isinstance(value, dict) else enumerate(value) if isinstance(value, list) else ()
        return [found for key, item in inside if key not in ("uid", "id", "key", "type", "kind", "lines", "messages", "corrects")
                for found in self.texts(item, (*path, key))]

    def all_texts(self):
        return [(part, *path) for part in ("persons", "general") for path in self.texts(self.built[part])]

    def at(self, built, path):
        for key in path:
            built = built[key]
        return built

    def test_the_example_holds_every_kind(self):
        kinds = [kind for kind, _, _ in lookup.reader_rows(self.built).values()]
        self.assertEqual({kind: kinds.count(kind) for kind in kinds}, {"habit": 6, "statement": 1, "meaning": 1, "channel": 1})
        fields = {path[-1] if isinstance(path[-1], str) else path[-2] for path in self.all_texts()}
        self.assertEqual(fields, {"names", "usable", "item", "sentence", "words", "term", "speaker"})

    def test_every_text_is_in_front_of_the_reader(self):
        lookup.save("build/entries.json", self.built)
        self.run_command("reader")
        shown = "".join(p.read_text() for p in (self.work / "in/reader").iterdir())
        for path in self.all_texts():
            with self.subTest(path=path):
                self.assertIn(self.at(self.built, path), shown)
        for row in lookup.sheet_and_pages(self.built)[0].splitlines()[1:-1]:
            kind, key, *_ = row.split("\t")
            if kind != "person":
                self.assertIn(f"{key}.", shown)

    def test_no_text_can_change_without_a_new_verdict(self):
        lookup.write("out/reader/part-01.jsonl", judge(self.built))
        lookup.judged(self.built)
        for path in self.all_texts():
            changed = json.loads(json.dumps(self.built))
            self.at(changed, path[:-1])[path[-1]] += "qux"
            with self.subTest(path=path), self.assertRaisesRegex(SystemExit, "have no verdict"):
                lookup.judged(changed)

    def test_whatever_is_dropped_nothing_unread_moves_up(self):
        shown = lookup.reader_rows(self.built)
        habits = [h["key"] for h in self.built["persons"]["1"]["habits"]]
        for n in range(len(habits)):
            text, pages, _ = lookup.sheet_and_pages(lookup.without(self.built, set(habits[:n])))
            stored_keys = {key for key in self.built["keys"] if key in text + bodies(pages)}
            self.assertTrue(stored_keys)
            self.assertLessEqual(stored_keys, set(shown))


class Renamed(Rig):
    def setUp(self):
        super().setUp()
        self.build_args, _ = self.listed()
        self.run_command(*self.build_args)
        self.read()
        self.run_command("publish")

    def test_a_forgotten_entry_does_not_survive_on_a_renamed_page(self):
        page = self.node("Twitch/100200300/person/5002")
        self.server.nodes[page]["name"] = "the fox"
        lookup.write("drop.txt", "s-880300\n")
        self.assertIn("other nodes emptied 1\n", self.run_command("publish"))
        self.assertNotIn(b"stamps", b"".join(self.server.content.values()))

    def test_a_renamed_sheet_is_emptied_and_replaced(self):
        old = self.node("Lookup sheet Twitch/100200300")
        self.server.nodes[old]["name"] = "old"
        self.run_command("publish")
        self.assertEqual(self.server.content[old], b"Nothing is stored.\n")
        self.assertEqual(self.server.content[self.node("Lookup sheet Twitch/100200300")], FIXTURE.read_bytes())

    def test_a_renamed_anchor_stops_before_any_write(self):
        self.server.nodes[self.node("Lookup anchor Twitch/100200300")]["name"] = "old"
        nodes, writes = len(self.server.nodes), len(self.server.writes)
        with self.assertRaisesRegex(SystemExit, "anchor"):
            self.run_command("publish")
        self.assertEqual((len(self.server.nodes), len(self.server.writes)), (nodes, writes))

    def test_other_nodes_at_the_anchor_are_left_alone(self):
        self.server.nodes[900] = {"type": "task", "name": "a task"}
        self.server.content[900] = b"text"
        self.server.links.add(frozenset((900, self.node("Lookup anchor Twitch/100200300"))))
        self.run_command("publish")
        self.assertEqual(self.server.content[900], b"text")

    def test_the_next_live_publish_empties_a_look(self):
        self.run_command(*self.build_args, "--up-to-chat", "1")
        self.read()
        self.run_command("publish", "--look")
        look = [i for i, n in self.server.nodes.items() if n["name"].endswith(" - look")]
        self.assertEqual(len(look), 2)
        self.run_command(*self.build_args)
        self.read()
        self.run_command("publish")
        self.assertEqual({self.server.content[i] for i in look}, {b"Nothing is stored.\n"})

    def test_a_person_forgotten_in_a_look_is_emptied_there(self):
        built = lookup.load("build/entries.json")
        built.update(upToChat=1, lastChat=8)
        graph = lookup.Graph(lookup.graph_api())
        lookup.publish_data(graph, built, True)
        page = self.node("Twitch/100200300/person/5002 - look")
        self.assertIn(b"stamps", self.server.content[page])
        lookup.write("drop.txt", "s-880300\n")
        live = self.server.content[self.node("Twitch/100200300/person/5002")]
        lookup.publish_data(graph, built, True)
        self.assertEqual(self.server.content[page], b"Nothing is stored.\n")
        self.assertEqual(self.server.content[self.node("Twitch/100200300/person/5002")], live)


class Forget(Rig):
    def test_a_habit_dropped_by_hand_is_gone(self):
        build_args, _ = self.listed()
        self.run_command(*build_args)
        self.read()
        self.run_command("publish")
        lookup.write("drop.txt", lookup.load("build/entries.json")["persons"]["5001"]["habits"][0]["key"] + "\n")
        self.run_command("publish")
        self.assertNotIn(b"zorpHi", b"".join(self.server.content.values()))

    def test_a_dropped_meaning_leaves_the_kept_list_and_the_next_build(self):
        build_args, _ = self.listed()
        kept = self.work / "meanings.json"
        other = {**json.loads(kept.read_text())[0], "term": "BLARP", "sentence": "BLARP rings a bell"}
        lookup.write("meanings.json", json.dumps(json.loads(kept.read_text()) + [other]))
        frozen = (self.work / "frozen.json").read_text()
        self.run_command(*build_args)
        dropped = [e["key"] for e in lookup.load("build/entries.json")["general"] if e["term"] == "FNORP"]
        self.read(drop=dropped)
        kept.rename(self.work / "away.json")
        with self.assertRaisesRegex(SystemExit, "nothing was purged"):
            self.run_command("purge")
        self.assertTrue((self.work / "frozen.json").exists())
        (self.work / "away.json").rename(kept)
        self.run_command("purge")
        self.assertEqual(json.loads(kept.read_text()), [other])
        self.assertFalse(any("FNORP turns" in p.read_text() and p != kept for p in self.work.rglob("*") if p.is_file()))
        lookup.write("frozen.json", frozen)
        self.run_command(*build_args)
        self.assertEqual([e["term"] for e in lookup.load("build/entries.json")["general"]], ["BLARP"])

    def test_forget_after_the_chats_are_purged(self):
        build_args, _ = self.listed()
        self.run_command(*build_args)
        self.run_command("reader")
        self.read(drop=("s-880121",))
        self.run_command("publish")
        sheet = self.node("Lookup sheet Twitch/100200300")
        lookup.write("forget.txt", "x")
        for name in ("frozen.json.tmp", "in/list/batch-01.txt.tmp", "build/entries.json.tmp"):
            (self.work / name).write_text("recorded chat")
        self.run_command("purge")
        left = {str(p.relative_to(self.work)) for p in self.work.rglob("*") if p.is_file()}
        self.assertEqual(left, {"meanings.json", "build/entries.json", "out/reader/part-01.jsonl"})
        self.assertNotIn("clockwork", (self.work / "build/entries.json").read_text())

        before = len(self.server.writes)
        self.run_command("publish")
        self.assertEqual(len(self.server.writes), before)

        lookup.write("drop.txt", "s-880300\n")
        self.assertIn("keys dropped by hand 1\n", self.run_command("publish"))
        page = self.server.content[self.node("Twitch/100200300/person/5002")]
        self.assertNotIn(b"stamps", page)
        self.assertEqual(self.node("Lookup sheet Twitch/100200300"), sheet)
        self.run_command("purge")
        self.assertNotIn("stamps", (self.work / "build/entries.json").read_text())
        self.run_command("apply")

    def test_a_mistyped_key_is_not_ignored(self):
        build_args, _ = self.listed()
        self.run_command(*build_args)
        self.read()
        for wrong in ("s-88030", "S-880300", "h-000000000000"):
            lookup.write("drop.txt", f"s-880300\n{wrong}\n")
            for command in ("apply", "publish", "purge"):
                with self.assertRaisesRegex(SystemExit, r"line\(s\) \[2\]"):
                    self.run_command(command)
        self.assertEqual(self.server.writes, [])
        self.assertTrue((self.work / "frozen.json").exists())
        lookup.write("drop.txt", "s-880300\n")
        self.run_command(*build_args, "--up-to-chat", "1")
        self.read()
        self.assertIn("keys dropped by hand 1", self.run_command("apply"))

    def test_only_the_dropped_one_of_two_meanings_of_a_term_goes(self):
        build_args, _ = self.listed()
        first = json.loads((self.work / "meanings.json").read_text())[0]
        line = lookup.load("frozen.json")["lines"][-1]
        elsewhere = {**first, "lines": [line["ref"]], "uid": line["uid"], "atMs": line["atMs"]}
        reworded = {**first, "sentence": "FNORP rings a bell."}
        lookup.write("meanings.json", json.dumps([first, elsewhere, reworded]))
        self.run_command(*build_args)
        dropped = next(e["key"] for e in lookup.load("build/entries.json")["general"]
                       if e["lines"] == first["lines"] and "lights" in e["sentence"])
        self.read(drop=(dropped,))
        self.run_command("purge")
        self.assertEqual(json.loads((self.work / "meanings.json").read_text()), [elsewhere, reworded])

    def test_purge_before_a_build_keeps_the_listers_files(self):
        self.listed()
        self.run_command("purge")
        left = {str(p.relative_to(self.work)) for p in self.work.rglob("*") if p.is_file()}
        self.assertEqual(left, {"meanings.json", "out/list/batch-01.jsonl"})


class Messages(Rig):
    def message(self, **changes):
        return {"id": "5", "service": "Twitch", "channel": "7", "time": "2026-01-02T03:04:05.6789Z",
                "chunks": [{"type": 0, "data": " two  words "}, {"type": "Emote", "code": "Kappa"}, {"type": 3, "data": "no"}],
                "user": {"service": "Twitch", "serviceId": "42", "name": "Ada"}, "source": {"kind": "twitch"}, **changes}

    def test_decode_keeps_what_ai_core_reads(self):
        line = {"id": "5", "speaker": "Ada", "text": "two words Kappa", "own": False, "atMs": 1767323045678, "uid": "42"}
        self.assertEqual(lookup.decode([self.message()], "Twitch/7"), [line])
        reply = self.message(user={"service": "Twitch", "serviceId": "GangolfBot", "name": "GangolfBot"}, source=None,
                             delivery={"state": "submitted"})
        self.assertTrue(lookup.decode([reply], "Twitch/7")[0]["own"])
        for changes in ({"channel": "8"}, {"source": None}, {"source": {"kind": "twitch", "transport": "other"}}, {"chunks": []},
                        {"delivery": {"state": "sent"}}, {"user": {"service": "Twitch", "serviceId": "x", "name": "Ada"}}):
            with self.subTest(changes=changes):
                self.assertEqual(lookup.decode([self.message(**changes)], "Twitch/7"), [])

    def test_times(self):
        for value in ("2026-01-02T03:04:05.6789Z", "2026-01-02T03:04:05.678", "2026-01-02T04:04:05.678999999+01:00"):
            self.assertEqual(lookup.stamp_ms(value), 1767323045678)

    def test_every_page_is_read_and_a_changed_history_is_refused(self):
        self.server.messages = [self.message(id=str(i)) for i in range(5)]
        self.assertEqual([m["id"] for m in lookup.stored_messages(lookup.message_api())], ["0", "1", "2", "3", "4"])
        self.server.changed = 1
        with self.assertRaisesRegex(SystemExit, "changed while"):
            lookup.stored_messages(lookup.message_api())

    def test_private_folder_is_required(self):
        inside = self.work / "checkout" / "folder"
        inside.mkdir(parents=True, mode=0o700)
        (self.work / "checkout" / ".git").touch()
        with patch.dict(os.environ, GANGOLF_LOOKUP_DIR=str(inside)), self.assertRaisesRegex(SystemExit, "inside a checkout"):
            lookup.private()
        self.work.chmod(0o755)
        with self.assertRaisesRegex(SystemExit, "0700"):
            lookup.private()
        with patch.dict(os.environ), self.assertRaisesRegex(SystemExit, "set GANGOLF_LOOKUP_DIR"):
            del os.environ["GANGOLF_LOOKUP_DIR"]
            lookup.private()


class Nodes(Rig):
    def test_same_name_or_foreign_type_stops_before_any_write(self):
        graph = lookup.Graph(lookup.graph_api())
        for nodes in ([("person-page", "n"), ("person-page", "n")], [("task", "n")]):
            self.server.nodes = {100 + i: {"type": t, "name": n} for i, (t, n) in enumerate(nodes)}
            with self.assertRaises(SystemExit):
                graph.ensure("n", "person-page", 0)
            self.assertEqual((len(self.server.nodes), self.server.writes), (len(nodes), []))


if __name__ == "__main__":
    unittest.main()
