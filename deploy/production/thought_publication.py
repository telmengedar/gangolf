"""Shared offline preparation of a thought-process publication from a pinned source and candidate."""

import argparse
import copy
import json
from dataclasses import dataclass
from pathlib import Path

from prepare_chat_robustness_publication import positive_id, receipt, transition_hash, write_manifest
from prepare_persona_publication import digest, encoded, remap_step, require
from prepare_qwen4_publication import strict_json


CHANNEL = "Twitch/85767945"
EXTERNAL = {148925, 149467}


def remap_content(row, mapping):
    """Rewrite the node references a step or the memorize tool holds; every other body is verbatim."""
    if row["type"] == "process-step":
        step = json.loads(remap_step(row["content"], mapping))
        filtered = step.get("input", {}).get("filter")
        if filtered:
            filtered["linkedto"] = [mapping.get(value, value) for value in filtered["linkedto"]]
        return encoded(step)
    if row["type"] == "process-tool":
        tool = json.loads(row["content"])
        tool["memory"]["anchor"] = mapping.get(tool["memory"]["anchor"], tool["memory"]["anchor"])
        return encoded(tool)
    return row["content"]


@dataclass(frozen=True)
class ThoughtPublication:
    """One pinned thought publication: its inputs, the members it keeps and its way back."""

    description: str
    source_sha256: str
    candidate_sha256: str
    source_root: int
    borrowed: frozenset
    rollback_selectors: dict
    source_path: Path
    candidate_path: Path

    def check_inputs(self, candidate, source):
        """Bind the remap to the pinned live snapshot and the pinned candidate."""
        require(digest(encoded(source)) == self.source_sha256, "source snapshot changed")
        require(digest(encoded(candidate)) == self.candidate_sha256, "candidate changed")
        artifact = candidate["artifact"]
        require(artifact["sourceSnapshotSha256"] == self.source_sha256, "candidate is not built on this snapshot")
        require(set(source["roots"]) == {str(self.source_root)}, "source root changed")
        require({row["id"] for row in candidate["externalNodes"]} == EXTERNAL
                and all("content" not in row and row in source["externalNodes"] for row in candidate["externalNodes"]),
                "protected metadata changed")
        for key in self.borrowed:
            require(candidate["members"][str(key)] == source["members"][str(key)], "borrowed definition changed")
        return set(artifact["ownedNodeIds"])

    def check_mapping(self, mapping, owned, source):
        """Require an exact injective receipt disjoint from every source and borrowed identity."""
        require(set(mapping) == owned and all(type(key) is int for key in mapping),
                "allocation must cover exactly the owned keys")
        require(all(positive_id(value) for value in mapping.values()), "IDs must be positive int64 values")
        reserved = {int(key) for key in source["members"]} | {self.source_root} | self.borrowed | {
            row["id"] for row in source["externalNodes"]}
        require(len(set(mapping.values())) == len(owned) and not set(mapping.values()) & (reserved | owned),
                "allocated IDs collide with each other or retained identities")

    def prepare(self, candidate, source, mapping, fake=False):
        """Remap the owned payloads and pin root members and edges to the allocated identities."""
        owned = self.check_inputs(candidate, source)
        self.check_mapping(mapping, owned, source)
        root_key, root = next(iter(candidate["roots"].items()))
        members = {}
        for key, original in candidate["members"].items():
            row = copy.deepcopy(original)
            if int(key) in owned:
                row["id"] = mapping[int(key)]
                row["content"] = remap_content(row, mapping)
                row.update(sha256=digest(row["content"]), bytes=len(row["content"].encode()))
            members[str(row["id"])] = row
        links = copy.deepcopy(candidate["links"])
        for edge in links:
            for field in ("sourceId", "targetId"):
                edge[field] = mapping.get(edge[field], edge[field])
            strict_json(edge["context"])
        definition = strict_json(root["content"])
        hashes = {row["id"]: row["sha256"] for row in list(members.values()) + candidate["externalNodes"]}
        definition["entry"] = mapping[definition["entry"]]
        for item in definition["members"]:
            item["id"] = mapping.get(item["id"], item["id"])
            item["sha256"] = hashes[item["id"]]
        definition["transitionsSha256"] = transition_hash(links)
        root = copy.deepcopy(root)
        root.update(id=mapping[int(root_key)], content=encoded(definition))
        root.update(sha256=digest(root["content"]), bytes=len(root["content"].encode()))
        return {
            "state": "offline-fake-ids" if fake else "offline-allocated-ids-unqualified",
            "candidateSha256": self.candidate_sha256,
            "sourceSnapshotSha256": self.source_sha256,
            "allocationMap": {str(key): mapping[key] for key in sorted(mapping)},
            "memberWrites": [members[str(mapping[key])] for key in sorted(owned - {int(root_key)})],
            "links": links,
            "rootWritesLast": [root],
            "borrowedMembers": [members[str(key)] for key in sorted(self.borrowed)],
            "externalNodes": copy.deepcopy(candidate["externalNodes"]),
            "sourcePins": [{key: row[key] for key in ("id", "bytes", "sha256")}
                           for row in list(source["members"].values()) + list(source["roots"].values())
                           + source["externalNodes"]],
            "thoughtSetting": f"{CHANNEL}={root['id']}",
            "expectedOwnerId": 3,
            "allocationMetadata": {"access": "Read, Write", "skipEmbedding": True},
            "rollbackSelectors": dict(self.rollback_selectors),
            "requiredGates": ["fresh-source-and-borrowed-pins", "step-code-probe-on-running-service",
                              "native-full-Engine-fake", "actual-ID-native-repeat-before-root",
                              "independent-QA", "Ops-publication-release"],
        }

    def main(self):
        """Read the pinned inputs and emit only a new local preparation manifest."""
        parser = argparse.ArgumentParser(description=self.description)
        parser.add_argument("--candidate", type=Path, default=self.candidate_path)
        parser.add_argument("--source", type=Path, default=self.source_path)
        mode = parser.add_mutually_exclusive_group(required=True)
        mode.add_argument("--fake-ids", action="store_true")
        mode.add_argument("--allocation-map", type=Path)
        parser.add_argument("--output", type=Path, required=True)
        args = parser.parse_args()
        candidate = strict_json(args.candidate.read_bytes().decode("utf-8"))
        source = strict_json(args.source.read_bytes().decode("utf-8"))
        owned = set(candidate["artifact"]["ownedNodeIds"])
        mapping = ({old: 920000001 + index for index, old in enumerate(sorted(owned))} if args.fake_ids
                   else receipt(args.allocation_map.read_text(encoding="utf-8"), owned))
        result = self.prepare(candidate, source, mapping, args.fake_ids)
        write_manifest(args.output, result)
        print(json.dumps({"ownedNodes": len(mapping), "edges": len(result["links"]),
                          "sha256": digest(args.output.read_text(encoding="utf-8")),
                          "nativeQualification": "unverified", "state": result["state"]}))
