"""Tests on invented chat and invented log lines; no containers or production service."""
import argparse
import contextlib
import io
import json
import signal
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import lookup_sheet
import lookup_stream as tool
import test_lookup_sheet as sheet_tests

SINCE, UNTIL = tool.moment("2026-01-31T18:00:00Z"), tool.moment("2026-01-31T23:00:00Z")


def row(msg, second=0, hour=19, channel="100200300", **fields):
    return json.dumps({"time": f"2026-01-31T{hour}:00:{second:02d}.123456789Z", "level": "INFO", "msg": msg,
                       "service": "Twitch", "channel": channel, **fields})


def looked(outcome="used", keys=("h-1",), took=0, **more):
    return row("lookup", outcome=outcome, tookMs=took, people=1, entries=len(keys), keys=list(keys), **more)


def turn(outcome="submitted", took=2000, **more):
    return row("turn", outcome=outcome, tookMs=took, **more)


KINDS = {"h-1": "habit", "h-2": "habit", "s-5": "statement"}


def report(*lines):
    return tool.report(counted(*lines), KINDS)


def counted(*lines):
    return tool.count(tool.log_rows("\n".join(lines), SINCE, UNTIL), "Twitch/100200300")


class Counts(unittest.TestCase):
    def test_a_stream(self):
        lines = []
        for _ in range(4):
            lines += [looked(keys=("h-1", "s-5")), turn(took=3000)]
        lines += [looked(keys=("h-2",), took=40), turn(outcome="replied")]
        lines += [looked(outcome="none", keys=(), took=2), turn(took=1000)]
        lines += [looked(outcome="slow", keys=(), took=1500), turn(outcome="neutral-degraded", took=1000)]
        text = report(*lines)
        for expected in ("replies 7", "replies with a look-up 5", "look-ups none 1, slow 1, used 5",
                         "different habits passed on 2, more than once 1, most often 4",
                         "added delay per reply (look-up): median 0 ms, most 1500 ms",
                         "model time with a look-up: median 3000 ms, most 3000 ms",
                         "model time without: median 1000 ms, most 1000 ms",
                         "entries passed on in more than 3 replies 2\n  h-1 4\n  s-5 4"):
            self.assertIn(expected, text)

    def test_three_replies_are_not_too_many(self):
        text = report(*[looked(), turn()] * 3)
        self.assertTrue(text.endswith("entries passed on in more than 3 replies 0"))

    def test_a_habit_passed_on_twice_is_a_repeat(self):
        self.assertIn("habits passed on 1, more than once 1, most often 2", report(*[looked(), turn()] * 2))
        self.assertIn("habits passed on 1, more than once 0, most often 1", report(looked(), turn()))

    def test_the_build_says_what_is_a_habit_not_the_key(self):
        lines = [looked(keys=("h-1", "x")), turn()] * 2
        text = tool.report(counted(*lines), {"h-1": "statement", "x": "statement"})
        self.assertIn("habits passed on 0, more than once 0", text)
        self.assertIn("entries this build does not know 0", text)
        self.assertIn("entries this build does not know 2", tool.report(counted(*lines), {}))

    def test_a_retry_went_out_without_the_look_up(self):
        for message in tool.RETRY:
            found = counted(looked(), row(message), turn())
            self.assertEqual((found["keys"], found["replies"][0]["retried"]), ({}, True))
        self.assertEqual(counted(looked(), row("run failed"), turn(), looked(), turn())["keys"], {"h-1": 1})

    def test_only_replies_count(self):
        found = counted(looked(), turn(outcome="chose-silence"), looked(), turn(outcome="post-failed"), turn(outcome="too-short"),
                        turn(outcome="addressed-elsewhere"))
        self.assertEqual((found["replies"], found["keys"], found["without a reply"]), ([], {}, 2))

    def test_a_look_up_belongs_to_its_own_turn(self):
        cut_off = counted(looked(keys=("h-1",)), looked(keys=("h-2",)), turn(), turn())
        self.assertEqual((cut_off["keys"], [r["used"] for r in cut_off["replies"]]), ({"h-2": 1}, [True, False]))
        mixed = counted(looked(), looked(keys=("h-9",), channel="7"), turn(channel="7"), turn())
        self.assertEqual(mixed["keys"], {"h-1": 1})

    def test_only_the_given_time_and_json_lines(self):
        found = counted("panic: no json", "[]", "7", looked(hour=17), turn(hour=17), looked(), turn(),
                        looked(hour=23), turn(hour=23))
        self.assertEqual(found["keys"], {"h-1": 1})

    def test_times_with_any_number_of_digits(self):
        for value in ("2026-01-31T18:00:00.5Z", "2026-01-31T18:00:00.50Z", "2026-01-31T18:00:00.500000000Z"):
            self.assertEqual(tool.moment(value).microsecond, 500000)

    def test_command_reads_a_saved_log(self):
        with tempfile.TemporaryDirectory() as folder, patch.dict("os.environ", GANGOLF_LOOKUP_DIR=folder):
            log = Path(folder) / "log"
            lookup_sheet.save("build/entries.json", {"channel": "Twitch/100200300", "keys": KINDS})
            log.write_text(looked() + "\n" + turn() + "\n")
            command = ["counts", "--since", "2026-01-31T18:00:00Z", "--log", str(log)]
            with contextlib.redirect_stdout(io.StringIO()) as out:
                tool.main(command)
            self.assertIn("replies with a look-up 1\n", out.getvalue())
            log.write_text("")
            with self.assertRaisesRegex(SystemExit, "no log line"):
                tool.main(command)

    def test_a_time_needs_a_zone(self):
        for value in ("2026-01-31T18:00:00", "yesterday"):
            with self.assertRaises(argparse.ArgumentTypeError):
                tool.instant(value)


class ForgetLines(sheet_tests.Rig):
    def test_what_may_ask_to_forget(self):
        for text in ("Gangolf forget that", "please FORGET what i said", "don’t remember this", "stop saving my stuff",
                     "delete that about me", "can you wipe my profile", "vergiss das",
                     "i don't want you to remember that", "please don't mention that again",
                     "that was private, don't write it down", "scratch that", "keep that to yourself",
                     "you never heard that, ok? never repeat it", "please get rid of what i told you", "leave me out of this",
                     "not something you should bring up", "i shouldn't have said that", "take that back out of your notes",
                     "off the record please", "stop talking about my snails", "i'd rather you kept quiet, say nothing"):
            self.assertTrue(tool.asks_to_forget(text), text)
        for text in ("good evening", "i remember that game well", "the snail race starts", "save the snails"):
            self.assertFalse(tool.asks_to_forget(text), text)

    def test_no_line_can_stall_the_search(self):
        def stalled(*_):
            raise AssertionError("one line takes longer than a second")

        self.addCleanup(signal.signal, signal.SIGALRM, signal.signal(signal.SIGALRM, stalled))
        self.addCleanup(signal.setitimer, signal.ITIMER_REAL, 0)
        for start in ("", "no ", "don't ", "remove ", "should not have ", "never mind"):
            for unit in ("'", "’", "' ", "a'", "a ", "a", ".", "-", " ", "_", "n", "n't", "n't ", "no ", "no'", "not ", "forge",
                         "remove ", "get rid of ", "x’ ’"):
                line = start + unit * (2000 // len(unit))
                with self.subTest(start=start, unit=unit):
                    signal.setitimer(signal.ITIMER_REAL, 1)
                    tool.asks_to_forget(line)
                    lookup_sheet.habits(lookup_sheet.freeze([{"id": "1", "speaker": "Ada", "text": line, "own": False, "atMs": 0,
                                                              "uid": "1"}]), [], 9)
                    signal.setitimer(signal.ITIMER_REAL, 0)

    def test_lines_since_a_time_with_the_persons_entries(self):
        build_args, _ = self.listed()
        self.run_command(*build_args)
        built = lookup_sheet.load("build/entries.json")
        built["general"].append({"key": "c-990002", "type": "fact", "uid": "5002", "speaker": "OldFox", "words": ["lamp race"],
                                 "sentence": "The lamp race is on"})
        built["persons"]["5002"]["statements"].append({**built["persons"]["5002"]["statements"][0], "key": "s-880301",
                                                       "sentence": "says they paint lamps"})
        built["keys"]["s-880301"] = "statement"
        lookup_sheet.save("build/entries.json", built)
        self.read()
        lookup_sheet.write("drop.txt", "s-880301\n")
        chat = sheet_tests.Chat()
        chat.say(0, "5002", "OldFox", "forget the old days")
        chat.say(5, "5003", "RedFox", "nice weather")
        chat.say(5, "5002", "OldFox", "gangolf forget that", mid=990001)
        chat.say(5, "GangolfBot", "GangolfBot", "I will forget that", own=True)
        self.server.messages = sheet_tests.stored(chat)
        since = lookup_sheet.when(chat.rows[1]["atMs"]).replace(" ", "T") + "Z"
        with contextlib.redirect_stdout(io.StringIO()) as out:
            tool.main(["forget", "--since", since])
        self.assertIn("that may ask to forget 1\n", out.getvalue())
        self.assertNotIn("OldFox", out.getvalue())
        text = (self.work / "forget.txt").read_text()
        self.assertEqual((self.work / "forget.txt").stat().st_mode & 0o777, 0o600)
        for expected in ("message 990001", "| RedFox | nice weather", "> ", "stored: s-880300 | says they collect stamps"):
            self.assertIn(expected, text)
        self.assertIn("stored: c-990002 | The lamp race is on", text)
        self.assertNotIn("old days", text)
        self.assertNotIn("clockwork", text)
        self.assertNotIn("paint lamps", text)
        self.assertEqual(self.server.writes, [])


if __name__ == "__main__":
    unittest.main()
