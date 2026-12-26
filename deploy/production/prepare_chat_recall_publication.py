"""Prepare the recall process or the memory chat process offline; never allocate, publish or call a model.

The recall process is prepared once per channel and reads that channel's lookup sheet, the node given with
--sheet. A private replay copy names the sheet built for the replay instead.
Output is a preparation manifest that still needs native Load and QA.
"""

import argparse
import copy
import json
from pathlib import Path

import prepare_chat_plain_text_publication as plain_text
from prepare_chat_robustness_publication import positive_id, receipt, transition_hash, write_manifest
from prepare_persona_publication import digest, encoded, remap_step, require
from prepare_qwen4_publication import strict_json


RECALL_CANDIDATE_JSON_SHA256 = "0b8c859028269f752c10a1a4208ec359b489a18b9867a26e3d865ede689ea782"
MEMORY_CANDIDATE_JSON_SHA256 = "b5591ed5ab1adc457a4ca5ffb5a5103c0461906ee9b31ba281e025e4af7bfe58"
HIGHEST_LIVE_WORKFLOW_ID = 158927
LIVE_CHAT_ROOT = 158923
WORKFLOWS = Path(__file__).resolve().parents[2] / "ai-core/workflows"
CANDIDATES = {
    "recall": (WORKFLOWS / "chat-recall-candidate.json", RECALL_CANDIDATE_JSON_SHA256),
    "memory": (WORKFLOWS / "chat-memory-candidate.json", MEMORY_CANDIDATE_JSON_SHA256),
}


def check_recall_target(channel, sheet):
    """Require a named channel and a sheet newer than every live chat workflow."""
    service, separator, name = channel.partition("/")
    require(bool(service and separator and name), "channel must look like service/channel")
    require(positive_id(sheet) and sheet > HIGHEST_LIVE_WORKFLOW_ID,
            f"the lookup sheet must be a node ID above {HIGHEST_LIVE_WORKFLOW_ID}")


def pin_sheet(content, sheet):
    """Point the read step at one sheet."""
    step = json.loads(content)
    if step["kind"] != "action":
        return content
    step["input"]["id"] = sheet
    return encoded(step)


def prepare(kind, candidate, mapping, channel=None, sheet=None):
    """Remap the owned payloads and pin root members and edges to the allocated identities."""
    checksum = CANDIDATES[kind][1]
    require(digest(encoded(candidate)) == checksum, "candidate changed")
    owned = set(candidate["artifact"]["ownedNodeIds"])
    plain_text.check_mapping(mapping, owned)
    require(all(value > HIGHEST_LIVE_WORKFLOW_ID for value in mapping.values()),
            f"allocated IDs must be above {HIGHEST_LIVE_WORKFLOW_ID}, the highest ID of a live chat workflow")
    if kind == "recall":
        check_recall_target(channel, sheet)
        require(sheet not in mapping.values(), "the lookup sheet collides with an allocated ID")
    else:
        require(channel is None and sheet is None, "the memory chat process takes no recall target")
    root_key, root = next(iter(candidate["roots"].items()))
    members = {}
    for key, original in candidate["members"].items():
        row = copy.deepcopy(original)
        row["id"] = mapping[int(key)]
        if row["type"] == "process-step":
            row["content"] = remap_step(row["content"], mapping)
            if kind == "recall":
                row["content"] = pin_sheet(row["content"], sheet)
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
    if kind == "recall":
        root["name"] = f"{root['name']} {channel}"
        setting = {"recallSetting": f"{channel}={root['id']}"}
    else:
        setting = {"memoryChatSetting": str(root["id"])}
    return {
        "state": "offline-allocated-ids-unqualified",
        "candidateSha256": checksum,
        "allocationMap": {str(key): mapping[key] for key in sorted(mapping)},
        "memberWrites": [members[key] for key in sorted(members)],
        "links": links,
        "rootWritesLast": [root],
        "borrowedMembers": [],
        "externalNodes": [],
        "expectedOwnerId": 3,
        "allocationMetadata": {"access": "Read, Write", "skipEmbedding": True},
        "rollbackSelectors": {"chat": LIVE_CHAT_ROOT},
        "requiredGates": ["native-full-Engine-fake", "actual-ID-native-repeat-before-root",
                          "independent-QA", "Ops-publication-release"],
        **setting,
    }


def main():
    """Read the pinned candidate and the receipt and emit only a new local preparation manifest."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--process", choices=sorted(CANDIDATES), required=True)
    parser.add_argument("--allocation-map", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--channel")
    parser.add_argument("--sheet", type=int)
    args = parser.parse_args()
    if args.process == "recall" and None in (args.channel, args.sheet):
        parser.error("the recall process needs --channel and --sheet")
    candidate = strict_json(CANDIDATES[args.process][0].read_bytes().decode("utf-8"))
    owned = set(candidate["artifact"]["ownedNodeIds"])
    mapping = receipt(args.allocation_map.read_text(encoding="utf-8"), owned)
    result = prepare(args.process, candidate, mapping, args.channel, args.sheet)
    write_manifest(args.output, result)
    print(json.dumps({"ownedNodes": len(mapping), "edges": len(result["links"]),
                      "sha256": digest(args.output.read_text(encoding="utf-8")),
                      "nativeQualification": "unverified", "state": result["state"]}))


if __name__ == "__main__":
    main()
