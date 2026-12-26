"""Prepare the recall process or the memory chat process offline; never allocate, publish or call a model.

The recall process is prepared once per channel, pinned to that channel's clean thought anchor and to a
measured minimum similarity. --created-to limits it to older thoughts and is for a private replay copy only.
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


RECALL_CANDIDATE_JSON_SHA256 = "87213afdb2bec30226fedf0a9be896105df4ae9550e92bd0a4018e7a833610c4"
MEMORY_CANDIDATE_JSON_SHA256 = "c87e62d3389788cf1188c8d60c1f9d2146a87fe636303b86b475d3884fd85edc"
HIGHEST_LIVE_WORKFLOW_ID = 158927
LIVE_CHAT_ROOT = 158923
WORKFLOWS = Path(__file__).resolve().parents[2] / "ai-core/workflows"
CANDIDATES = {
    "recall": (WORKFLOWS / "chat-recall-candidate.json", RECALL_CANDIDATE_JSON_SHA256),
    "memory": (WORKFLOWS / "chat-memory-candidate.json", MEMORY_CANDIDATE_JSON_SHA256),
}


def check_recall_target(channel, anchor, min_similarity):
    """Require a named channel, an anchor newer than every earlier thought anchor and a usable similarity."""
    service, separator, name = channel.partition("/")
    require(bool(service and separator and name), "channel must look like service/channel")
    require(positive_id(anchor) and anchor > HIGHEST_LIVE_WORKFLOW_ID,
            f"the clean anchor must be a node ID above {HIGHEST_LIVE_WORKFLOW_ID}")
    require(0 < min_similarity < 1, "minimum similarity must lie between 0 and 1")


def pin_filter(content, anchor, min_similarity, created_to):
    """Narrow the search step to one anchor, a minimum similarity and optionally an age."""
    step = json.loads(content)
    search = step.get("input", {}).get("filter")
    if search is None:
        return content
    search.update(linkedto=[anchor], minSimilarity=min_similarity)
    if created_to:
        search["createdTo"] = created_to
    return encoded(step)


def prepare(kind, candidate, mapping, channel=None, anchor=None, min_similarity=None, created_to=None):
    """Remap the owned payloads and pin root members and edges to the allocated identities."""
    checksum = CANDIDATES[kind][1]
    require(digest(encoded(candidate)) == checksum, "candidate changed")
    owned = set(candidate["artifact"]["ownedNodeIds"])
    plain_text.check_mapping(mapping, owned)
    require(all(value > HIGHEST_LIVE_WORKFLOW_ID for value in mapping.values()),
            f"allocated IDs must be above {HIGHEST_LIVE_WORKFLOW_ID}, the highest ID of a live chat workflow")
    if kind == "recall":
        check_recall_target(channel, anchor, min_similarity)
        require(anchor not in mapping.values(), "the anchor collides with an allocated ID")
    else:
        require(channel is None and anchor is None and min_similarity is None and created_to is None,
                "the memory chat process takes no recall target")
    root_key, root = next(iter(candidate["roots"].items()))
    members = {}
    for key, original in candidate["members"].items():
        row = copy.deepcopy(original)
        row["id"] = mapping[int(key)]
        if row["type"] == "process-step":
            row["content"] = remap_step(row["content"], mapping)
            if kind == "recall":
                row["content"] = pin_filter(row["content"], anchor, min_similarity, created_to)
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
    parser.add_argument("--anchor", type=int)
    parser.add_argument("--min-similarity", type=float)
    parser.add_argument("--created-to")
    args = parser.parse_args()
    if args.process == "recall" and None in (args.channel, args.anchor, args.min_similarity):
        parser.error("the recall process needs --channel, --anchor and --min-similarity")
    candidate = strict_json(CANDIDATES[args.process][0].read_bytes().decode("utf-8"))
    owned = set(candidate["artifact"]["ownedNodeIds"])
    mapping = receipt(args.allocation_map.read_text(encoding="utf-8"), owned)
    result = prepare(args.process, candidate, mapping, args.channel, args.anchor, args.min_similarity, args.created_to)
    write_manifest(args.output, result)
    print(json.dumps({"ownedNodes": len(mapping), "edges": len(result["links"]),
                      "sha256": digest(args.output.read_text(encoding="utf-8")),
                      "nativeQualification": "unverified", "state": result["state"]}))


if __name__ == "__main__":
    main()
