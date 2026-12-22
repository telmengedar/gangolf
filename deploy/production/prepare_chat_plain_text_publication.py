"""Prepare the plain-text chat process offline; never allocate, publish or call a model.

Use --allocation-map with an exact Ops receipt.
Output is a preparation manifest that still needs native Load and QA.
"""

import argparse
import copy
import json
from pathlib import Path

from prepare_chat_robustness_publication import positive_id, receipt, transition_hash, write_manifest
from prepare_persona_publication import digest, encoded, remap_step, require
from prepare_qwen4_publication import strict_json


CANDIDATE_JSON_SHA256 = "dc119a6b41389b73f650fc7f02f8d8d183082f18fa065385caeae2d914981be6"
HIGHEST_LIVE_WORKFLOW_ID = 157873
DEFAULT_CANDIDATE = Path(__file__).resolve().parents[2] / "ai-core/workflows/chat-plain-text-candidate.json"


def check_mapping(mapping, owned):
    """Require an exact injective receipt of ids allocated after every live Gangolf workflow."""
    require(set(mapping) == owned and all(type(key) is int for key in mapping),
            "allocation must cover exactly the owned keys")
    require(all(positive_id(value) for value in mapping.values()), "IDs must be positive int64 values")
    require(len(set(mapping.values())) == len(owned) and not set(mapping.values()) & owned,
            "allocated IDs collide with each other or with candidate keys")
    require(all(value > HIGHEST_LIVE_WORKFLOW_ID for value in mapping.values()),
            f"allocated IDs must be above {HIGHEST_LIVE_WORKFLOW_ID}, the highest ID of a live or formerly live Gangolf workflow")


def prepare(candidate, mapping):
    """Remap the owned payloads and pin root members and edges to the allocated identities."""
    require(digest(encoded(candidate)) == CANDIDATE_JSON_SHA256, "candidate changed")
    owned = set(candidate["artifact"]["ownedNodeIds"])
    check_mapping(mapping, owned)
    root_key, root = next(iter(candidate["roots"].items()))
    members = {}
    for key, original in candidate["members"].items():
        row = copy.deepcopy(original)
        row["id"] = mapping[int(key)]
        if row["type"] == "process-step":
            row["content"] = remap_step(row["content"], mapping)
        row.update(sha256=digest(row["content"]), bytes=len(row["content"].encode()))
        members[int(key)] = row
    links = copy.deepcopy(candidate["links"])
    for edge in links:
        for field in ("sourceId", "targetId"):
            edge[field] = mapping[edge[field]]
    definition = strict_json(root["content"])
    definition["entry"] = mapping[definition["entry"]]
    for item in definition["members"]:
        item.update(sha256=members[item["id"]]["sha256"], id=mapping[item["id"]])
    definition["transitionsSha256"] = transition_hash(links)
    root = copy.deepcopy(root)
    root.update(id=mapping[int(root_key)], content=encoded(definition))
    root.update(sha256=digest(root["content"]), bytes=len(root["content"].encode()))
    return {
        "state": "offline-allocated-ids-unqualified",
        "candidateSha256": CANDIDATE_JSON_SHA256,
        "allocationMap": {str(key): mapping[key] for key in sorted(mapping)},
        "memberWrites": [members[key] for key in sorted(members)],
        "links": links,
        "rootWritesLast": [root],
        "borrowedMembers": [],
        "externalNodes": [],
        "expectedOwnerId": 3,
        "allocationMetadata": {"access": "Read, Write", "skipEmbedding": True},
        "rollbackSelectors": {"chat": 153587, "persona": 148925},
        "requiredGates": ["native-full-Engine-fake", "actual-ID-native-repeat-before-root",
                          "independent-QA", "Ops-publication-release"],
    }


def main():
    """Read the pinned candidate and the receipt and emit only a new local preparation manifest."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--candidate", type=Path, default=DEFAULT_CANDIDATE)
    parser.add_argument("--allocation-map", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    candidate = strict_json(args.candidate.read_bytes().decode("utf-8"))
    owned = set(candidate["artifact"]["ownedNodeIds"])
    mapping = receipt(args.allocation_map.read_text(encoding="utf-8"), owned)
    result = prepare(candidate, mapping)
    write_manifest(args.output, result)
    print(json.dumps({"ownedNodes": len(mapping), "edges": len(result["links"]),
                      "sha256": digest(args.output.read_text(encoding="utf-8")),
                      "nativeQualification": "unverified", "state": result["state"]}))


if __name__ == "__main__":
    main()
