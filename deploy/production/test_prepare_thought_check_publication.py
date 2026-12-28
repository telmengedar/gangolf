"""Exercise the chat-line check preparation: pins, exact delta from the live process, receipts and CLI."""

import contextlib
import copy
import io
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import prepare_thought_check_publication as tool
import prepare_thought_clean_publication as clean
from prepare_persona_publication import digest, encoded


GUARD_SHA256 = "0cacdc7daf7abb5960eecaeb4b5cac8de7ba0a1a4ce24fb56186da03b9d0b7ce"


def steps_of(rows):
    """Index the process steps of a member set by their key."""
    return {body["key"]: body for body in
            (json.loads(row["content"]) for row in rows if row["type"] == "process-step")}


class ThoughtCheckPreparationTests(unittest.TestCase):
    """Keep the candidate equal to the live process except for where the recalled thoughts travel."""

    def setUp(self):
        """Load fresh copies of the pinned inputs and a deterministic allocation."""
        self.candidate = json.loads(tool.DEFAULT_CANDIDATE.read_text())
        self.source = json.loads(tool.DEFAULT_SOURCE.read_text())
        self.owned = sorted(self.candidate["artifact"]["ownedNodeIds"])
        self.mapping = {old: 940000001 + index for index, old in enumerate(self.owned)}

    def test_source_snapshot_is_the_recorded_live_publication(self):
        """The snapshot rebuilds from the clean candidate to the manifest recorded at publication."""
        earlier = json.loads(clean.DEFAULT_CANDIDATE.read_text())
        ids = range(tool.SOURCE_ROOT, tool.SOURCE_ROOT + 17)
        live = clean.PUBLICATION.prepare(earlier, json.loads(clean.DEFAULT_SOURCE.read_text()),
                             dict(zip(sorted(earlier["artifact"]["ownedNodeIds"]), ids)))
        manifest = json.dumps(live, ensure_ascii=False, indent=2) + "\n"
        self.assertEqual(digest(manifest), self.source["artifact"]["publicationManifestSha256"])
        self.assertTrue(digest(manifest).startswith("9577250b"))
        self.assertEqual(self.source["roots"], {str(tool.SOURCE_ROOT): live["rootWritesLast"][0]})
        self.assertEqual(self.source["links"], live["links"])
        self.assertEqual(self.source["members"],
                         {str(row["id"]): row for row in live["memberWrites"] + live["borrowedMembers"]})

    def test_recalled_thoughts_reach_the_forming_step_and_no_later_one(self):
        """The forming step reads the recall export; no step hands it further."""
        result = tool.PUBLICATION.prepare(self.candidate, self.source, self.mapping)
        steps = steps_of(result["memberWrites"])
        self.assertIn("existingThoughts", steps["recall_thoughts"]["exports"])
        self.assertIn("existingThoughts", [item["key"] for item in steps["create_insight"]["context"]])
        readers = [key for key, step in steps.items()
                   if "existingThoughts" in [item["key"] for item in step.get("context", [])]]
        self.assertEqual(readers, ["create_insight"])
        exporters = [key for key, step in steps.items() if "existingThoughts" in step.get("exports", {})]
        self.assertEqual(exporters, ["recall_thoughts"])

    def test_check_instructions_name_no_earlier_thought(self):
        """The checking prompt lists the chat lines and the candidate only."""
        result = tool.PUBLICATION.prepare(self.candidate, self.source, self.mapping)
        rows = {row["id"]: row for row in result["memberWrites"]}
        check = next(row["id"] for row in result["memberWrites"]
                     if row["type"] == "process-step" and json.loads(row["content"])["key"] == "check_insight")
        prompt = next(rows[edge["sourceId"]]["content"] for edge in result["links"]
                      if edge["targetId"] == check and json.loads(edge["context"]).get("role") == "prompt")
        self.assertIn("latest, history and candidate.", prompt)
        self.assertNotIn("existingThoughts", prompt)
        self.assertNotIn("ecalled", prompt)
        self.assertEqual(digest(prompt), GUARD_SHA256)

    def test_every_transported_value_is_exported_by_each_predecessor(self):
        """No step binds a transport value that a step leading to it did not export."""
        result = tool.PUBLICATION.prepare(self.candidate, self.source, self.mapping)
        steps = {row["id"]: json.loads(row["content"]) for row in result["memberWrites"]
                 if row["type"] == "process-step"}
        bound = 0
        for edge in result["links"]:
            if json.loads(edge["context"])["kind"] != "process-transition":
                continue
            target = steps[edge["targetId"]]
            bindings = [item["value"] for item in target.get("context", []) if "value" in item]
            bindings += list(target.get("exports", {}).values()) + [target.get("input", {}).get("text")]
            bindings += [target.get("input", {}).get(name) for name in ("candidate", "query")]
            for binding in bindings:
                if binding and binding.get("source") == "transport":
                    bound += 1
                    self.assertIn(binding["path"], steps[edge["sourceId"]]["exports"], target["key"])
        self.assertGreater(bound, 0)

    def test_candidate_changes_only_the_thought_route_and_the_check_prompt(self):
        """Steps, edges, gate code, tool and other prompts equal the live ones apart from the named differences."""
        back = {new: int(old) for old, new in self.candidate["artifact"]["sourceToCandidateIds"].items()}
        live = self.source["members"]
        changed = []
        for row in self.candidate["members"].values():
            if row["id"] in tool.BORROWED:
                self.assertEqual(row, live[str(row["id"])])
                continue
            original = live[str(back[row["id"]])]
            self.assertEqual((row["type"], row["name"]), (original["type"], original["name"]))
            if row["content"] == original["content"]:
                continue
            if row["type"] == "process-prompt-template":
                changed.append("guard_template")
                expected = original["content"].replace(
                    "latest, history, existingThoughts and candidate", "latest, history and candidate").replace(
                    " Recalled thoughts are fallible context, not independent confirmation.", "")
                self.assertEqual(row["content"], expected)
                continue
            expected = json.loads(original["content"])
            changed.append(expected["key"])
            del expected["exports"]["existingThoughts"]
            if expected["key"] == "check_insight":
                expected["context"] = [item for item in expected["context"] if item["key"] != "existingThoughts"]
            self.assertEqual(json.loads(row["content"]), expected)
        self.assertEqual(sorted(changed),
                         ["check_insight", "create_insight", "guard_template", "screen_candidate"])
        translated = sorted((back.get(edge["sourceId"], edge["sourceId"]), back.get(edge["targetId"], edge["targetId"]),
                             edge["context"]) for edge in self.candidate["links"])
        self.assertEqual(translated, sorted((edge["sourceId"], edge["targetId"], edge["context"])
                                            for edge in self.source["links"]))
        before = json.loads(self.source["roots"][str(tool.SOURCE_ROOT)]["content"])
        after = json.loads(next(iter(self.candidate["roots"].values()))["content"])
        for field in ("inputs", "outputs", "version"):
            self.assertEqual(after[field], before[field])
        self.assertEqual(back[after["entry"]], before["entry"])

    def test_manifest_pins_members_and_edges_and_keeps_the_live_anchor(self):
        """Entry, hashes and edge digest follow the allocation; thoughts stay on the live anchor."""
        result = tool.PUBLICATION.prepare(self.candidate, self.source, self.mapping, True)
        self.assertEqual(result["state"], "offline-fake-ids")
        rows = {row["id"]: row for row in result["memberWrites"] + result["borrowedMembers"] + result["externalNodes"]}
        root = result["rootWritesLast"][0]
        definition = json.loads(root["content"])
        entry = next(row["id"] for row in result["memberWrites"] if row["type"] == "process-step"
                     and json.loads(row["content"])["key"] == "prepare_insight_query")
        self.assertEqual(definition["entry"], entry)
        self.assertEqual((len(result["memberWrites"]), len(result["links"]), len(rows)), (15, 17, 19))
        self.assertEqual({item["id"] for item in definition["members"]}, set(rows))
        for item in definition["members"]:
            self.assertEqual(item["sha256"], rows[item["id"]]["sha256"])
        edges = sorted([edge["sourceId"], edge["targetId"], edge["context"]] for edge in result["links"])
        self.assertEqual(definition["transitionsSha256"], digest(encoded(edges)))
        for row in result["memberWrites"] + [root]:
            self.assertEqual(row["sha256"], digest(row["content"]))
            self.assertEqual(row["bytes"], len(row["content"].encode()))
        written = {row["id"] for row in result["memberWrites"]} | {root["id"]}
        self.assertEqual(written, set(self.mapping.values()))
        for edge in result["links"]:
            self.assertLessEqual({edge["sourceId"], edge["targetId"]}, set(rows))
        recall = steps_of(result["memberWrites"])["recall_thoughts"]
        memorize = json.loads(next(row["content"] for row in result["memberWrites"] if row["type"] == "process-tool"))
        self.assertEqual(recall["input"]["filter"]["linkedto"], [160815])
        self.assertEqual(memorize["memory"]["anchor"], 160815)

    def test_manifest_pins_the_whole_live_process_and_names_the_way_back(self):
        """The way back is the live process id, with its root and every member pinned row by row."""
        result = tool.PUBLICATION.prepare(self.candidate, self.source, self.mapping)
        live = [*self.source["members"].values(), self.source["roots"][str(tool.SOURCE_ROOT)],
                *self.source["externalNodes"]]
        self.assertEqual(sorted((pin["id"], pin["bytes"], pin["sha256"]) for pin in result["sourcePins"]),
                         sorted((row["id"], row["bytes"], row["sha256"]) for row in live))
        self.assertEqual(len(result["sourcePins"]), 20)
        self.assertEqual(result["rollbackSelectors"], {"thought": 160799})
        self.assertEqual(result["thoughtSetting"], f"Twitch/85767945={result['rootWritesLast'][0]['id']}")
        self.assertEqual(result["requiredGates"],
                         ["fresh-source-and-borrowed-pins", "step-code-probe-on-running-service",
                          "native-full-Engine-fake", "actual-ID-native-repeat-before-root",
                          "independent-QA", "Ops-publication-release"])
        self.assertEqual(result["borrowedMembers"],
                         [self.source["members"]["149471"], self.source["members"]["160815"]])
        self.assertEqual(result["externalNodes"], self.candidate["externalNodes"])

    def test_receipt_refuses_every_collision_and_partial_allocation(self):
        """No allocation can overlap a retained identity or miss an owned key."""
        first = min(self.mapping)
        retained = [tool.SOURCE_ROOT, 160800, 160814, 160815, 149471, 148925, 149467]
        for value in retained + [True, 0, -1, 2**63, 1.5, "940000001", self.owned[3]]:
            mapping = {**self.mapping, first: value}
            with self.subTest(value=value), self.assertRaises(ValueError):
                tool.PUBLICATION.prepare(self.candidate, self.source, mapping)
        for mapping in [{key: value for key, value in self.mapping.items() if key != first},
                        {**self.mapping, first + 99: 949999999},
                        {**self.mapping, first: max(self.mapping.values())}]:
            with self.subTest(mapping=mapping), self.assertRaises(ValueError):
                tool.PUBLICATION.prepare(self.candidate, self.source, mapping)

    def test_changed_candidate_or_snapshot_is_refused(self):
        """A rewritten prompt or live member cannot be re-pinned by hash alone."""
        changed = copy.deepcopy(self.candidate)
        row = next(row for row in changed["members"].values() if row["type"] == "process-prompt-template")
        row["content"] += " "
        row.update(sha256=digest(row["content"]), bytes=len(row["content"].encode()))
        source = copy.deepcopy(self.source)
        source["links"][0]["context"] = "drift"
        for index, (candidate, snapshot) in enumerate([(changed, self.source), (self.candidate, source)]):
            with self.subTest(change=index), self.assertRaises(ValueError):
                tool.PUBLICATION.prepare(candidate, snapshot, self.mapping)

    def test_cli_is_create_only_and_records_the_way_back(self):
        """Receipt and fake modes write once, refuse overwrite and name the live process as rollback."""
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "output.json"
            allocation = Path(directory) / "allocation.json"
            allocation.write_text(json.dumps({str(key): value for key, value in self.mapping.items()}))
            argv = ["prepare", "--allocation-map", str(allocation), "--output", str(output)]
            with patch("sys.argv", argv), contextlib.redirect_stdout(io.StringIO()):
                tool.PUBLICATION.main()
            raw = output.read_text()
            manifest = json.loads(raw)
            self.assertEqual(manifest["state"], "offline-allocated-ids-unqualified")
            self.assertEqual(manifest["rollbackSelectors"], {"thought": 160799})
            self.assertEqual(manifest["expectedOwnerId"], 3)
            self.assertEqual(manifest["allocationMetadata"], {"access": "Read, Write", "skipEmbedding": True})
            self.assertEqual(manifest["allocationMap"], {str(key): value for key, value in self.mapping.items()})
            with patch("sys.argv", argv), self.assertRaises(FileExistsError):
                tool.PUBLICATION.main()
            self.assertEqual(output.read_text(), raw)
            fake = Path(directory) / "fake.json"
            with patch("sys.argv", ["prepare", "--fake-ids", "--output", str(fake)]), contextlib.redirect_stdout(io.StringIO()):
                tool.PUBLICATION.main()
            self.assertEqual(json.loads(fake.read_text())["state"], "offline-fake-ids")


if __name__ == "__main__":
    unittest.main()
