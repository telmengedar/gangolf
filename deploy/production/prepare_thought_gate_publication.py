"""Prepare the screened thought process offline; never allocate, publish or call a model.

Use --fake-ids for native qualification or --allocation-map for an exact Ops receipt.
Output is a preparation manifest that still needs native Load, the step-code probe and QA.
"""

import argparse
import copy
import json
from pathlib import Path

from prepare_chat_robustness_publication import positive_id, receipt, transition_hash, write_manifest
from prepare_persona_publication import digest, encoded, remap_step, require
from prepare_qwen4_publication import strict_json


SOURCE_JSON_SHA256 = "7db4d42795fb576d2429e61564ebc5d07252316cfad7114c9f28b6d080f36b12"
CANDIDATE_JSON_SHA256 = "29c8372f1685cb74bd87c904fad4f5234927fad14da30896f07921d779ddfa79"
SOURCE_ROOT = 153055
BORROWED = {149471, 149472, 152801, 152802, 152809}
EXTERNAL = {148925, 149467, 149468}
WORKFLOWS = Path(__file__).resolve().parents[2] / "ai-core/workflows"
DEFAULT_CANDIDATE = WORKFLOWS / "gangolf-thoughts-gate-candidate.json"
DEFAULT_SOURCE = WORKFLOWS / "gangolf-thoughts-gate-source.json"


def check_inputs(candidate, source):
    """Bind the remap to the pinned live snapshot and the pinned owner-authored candidate."""
    require(digest(encoded(source)) == SOURCE_JSON_SHA256, "source snapshot changed")
    require(digest(encoded(candidate)) == CANDIDATE_JSON_SHA256, "candidate changed")
    artifact = candidate["artifact"]
    require(artifact["sourceSnapshotSha256"] == SOURCE_JSON_SHA256, "candidate is not built on this snapshot")
    require(set(source["roots"]) == {str(SOURCE_ROOT)}, "source root changed")
    require({row["id"] for row in source["externalNodes"]} == EXTERNAL
            and all("content" not in row for row in source["externalNodes"]),
            "protected metadata changed")
    require(candidate["externalNodes"] == source["externalNodes"], "protected metadata changed")
    for key in BORROWED:
        require(candidate["members"][str(key)] == source["members"][str(key)], "borrowed definition changed")
    return set(artifact["ownedNodeIds"])


def check_mapping(mapping, owned, source):
    """Require an exact injective receipt disjoint from every source and borrowed identity."""
    require(set(mapping) == owned and all(type(key) is int for key in mapping),
            "allocation must cover exactly the owned keys")
    require(all(positive_id(value) for value in mapping.values()), "IDs must be positive int64 values")
    reserved = {int(key) for key in source["members"]} | {SOURCE_ROOT} | BORROWED | EXTERNAL
    require(len(set(mapping.values())) == len(owned) and not set(mapping.values()) & (reserved | owned),
            "allocated IDs collide with each other or retained identities")


def prepare(candidate, source, mapping, fake=False):
    """Remap the owned payloads and pin root members and edges to the allocated identities."""
    owned = check_inputs(candidate, source)
    check_mapping(mapping, owned, source)
    root_key, root = next(iter(candidate["roots"].items()))
    members = {}
    for key, original in candidate["members"].items():
        row = copy.deepcopy(original)
        if int(key) in owned:
            row["id"] = mapping[int(key)]
            if row["type"] == "process-step":
                row["content"] = remap_step(row["content"], mapping)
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
        "candidateSha256": CANDIDATE_JSON_SHA256,
        "sourceSnapshotSha256": SOURCE_JSON_SHA256,
        "allocationMap": {str(key): mapping[key] for key in sorted(mapping)},
        "memberWrites": [members[str(mapping[key])] for key in sorted(owned - {int(root_key)})],
        "links": links,
        "rootWritesLast": [root],
        "borrowedMembers": [members[str(key)] for key in sorted(BORROWED)],
        "externalNodes": copy.deepcopy(candidate["externalNodes"]),
        "sourcePins": [{key: row[key] for key in ("id", "bytes", "sha256")}
                       for row in list(source["members"].values()) + list(source["roots"].values())
                       + source["externalNodes"]],
        "expectedOwnerId": 3,
        "allocationMetadata": {"access": "Read, Write", "skipEmbedding": True},
        "rollbackSelectors": {"thought": SOURCE_ROOT},
        "requiredGates": ["fresh-source-and-borrowed-pins", "step-code-probe-on-running-service",
                          "native-full-Engine-fake", "actual-ID-native-repeat-before-root",
                          "independent-QA", "Ops-publication-release"],
    }


def main():
    """Read the pinned inputs and emit only a new local preparation manifest."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--candidate", type=Path, default=DEFAULT_CANDIDATE)
    parser.add_argument("--source", type=Path, default=DEFAULT_SOURCE)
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
    result = prepare(candidate, source, mapping, args.fake_ids)
    write_manifest(args.output, result)
    print(json.dumps({"ownedNodes": len(mapping), "edges": len(result["links"]),
                      "sha256": digest(args.output.read_text(encoding="utf-8")),
                      "nativeQualification": "unverified", "state": result["state"]}))


if __name__ == "__main__":
    main()
