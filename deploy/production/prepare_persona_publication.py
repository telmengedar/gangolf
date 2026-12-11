"""Prepare task41073 native payloads offline; never allocate, publish or call a model.

Run with --fake-ids for qualification, or --allocation-map with an Ops receipt.
Output is a preparation manifest, requiring native Load/render and independent QA.
"""

import argparse
import copy
import hashlib
import json
from pathlib import Path


CANDIDATE_SHA256 = "80040218fd4827631b13e3d0a5b213346d12fe6386610b3fd07a2d9ea3b74c69"
MERGE = "653ecd23231e10cb4f7b7c68b776e5d68c02fe4c"
ROOTS = {149466, 151111}
PROMPTS = {149469, 149470, 149479, 151114, 151126}
PERSONA = 148925
PERSONA_SHA256 = "8485a1e02add66c70d814981da4081458216f3621d2e6fb869022194a8e984d9"


def encoded(value):
    """Encode the JSON subset used by native Go TransitionHash, including HTML escapes."""
    return (json.dumps(value, ensure_ascii=False, separators=(",", ":"), sort_keys=True)
            .replace("&", "\\u0026").replace("<", "\\u003c").replace(">", "\\u003e")
            .replace("\u2028", "\\u2028").replace("\u2029", "\\u2029"))


def digest(content):
    """Hash exact UTF-8 bytes."""
    return hashlib.sha256(content.encode()).hexdigest()


def require(condition, message):
    """Refuse a mismatched bounded input before producing payloads."""
    if not condition:
        raise ValueError(message)


def allocation_ids(candidate):
    """Select roots, all executable steps and the five changed templates."""
    return ROOTS | PROMPTS | {
        int(key) for key, node in candidate["members"].items()
        if node["type"] == "process-step"
    }


def allocation_receipt(raw, expected):
    """Reject duplicate properties and noncanonical source keys before ID conversion."""
    def unique_object(pairs):
        require(len({key for key, _ in pairs}) == len(pairs), "duplicate allocation receipt key")
        return dict(pairs)

    receipt = json.loads(raw, object_pairs_hook=unique_object)
    require(isinstance(receipt, dict) and set(receipt) == {str(key) for key in expected},
            "allocation receipt must contain exactly the canonical 25 source ID keys")
    return {int(key): value for key, value in receipt.items()}


def remap_step(content, mapping):
    """Remap native node-reference fields without replacing literal numbers or strings."""
    step = json.loads(content)
    for item in step.get("context", []):
        if "node" in item:
            item["node"] = mapping.get(item["node"], item["node"])
    if "tool" in step:
        step["tool"] = mapping.get(step["tool"], step["tool"])
    if "tools" in step:
        step["tools"] = [mapping.get(value, value) for value in step["tools"]]
    return encoded(step)


def prepare(candidate, mapping, fake):
    """Produce root-last native writes plus borrowed readback and rollback requirements."""
    owned = allocation_ids(candidate)
    all_source = ROOTS | {int(key) for key in candidate["members"]} | {PERSONA}
    require(len(owned) == 25 and set(mapping) == owned, "allocation must cover exactly 25 owned source IDs")
    require(all(type(value) is int and 0 < value <= 2**63 - 1 for value in mapping.values()), "IDs must be positive int64 values")
    require(len(set(mapping.values())) == 25 and not (set(mapping.values()) & all_source), "allocated IDs must be unique and disjoint from all source IDs")
    require(set(map(int, candidate["roots"])) == ROOTS and len(candidate["members"]) == 32, "unexpected candidate topology")
    require(candidate["externalNodes"] == [{"id": PERSONA, "bytes": 1461, "sha256": PERSONA_SHA256}], "persona metadata changed")
    nodes = {}
    for key, original in candidate["members"].items():
        old = int(key)
        node = copy.deepcopy(original)
        node["id"] = mapping.get(old, old)
        if original["type"] == "process-step":
            node["content"] = remap_step(original["content"], mapping)
        nodes[old] = node
    links = copy.deepcopy(candidate["links"])
    require(len(links) == 31, "expected 31 native edges")
    for edge in links:
        require(edge["sourceId"] in owned or edge["targetId"] in owned, "borrowed-to-borrowed edge forbidden")
        for field in ("sourceId", "targetId"):
            edge[field] = mapping.get(edge[field], edge[field])
    root_writes = []
    for key, original in candidate["roots"].items():
        old = int(key)
        root = copy.deepcopy(original)
        definition = json.loads(root["content"])
        member_ids = {row["id"] for row in definition["members"]}
        for row in definition["members"]:
            member = row["id"]
            row["id"] = mapping.get(member, member)
            row["sha256"] = PERSONA_SHA256 if member == PERSONA else digest(nodes[member]["content"])
        definition["entry"] = mapping[definition["entry"]]
        if "exception" in definition and definition["exception"]:
            definition["exception"] = mapping[definition["exception"]]
        remapped_members = {mapping.get(value, value) for value in member_ids}
        rows = sorted([edge["sourceId"], edge["targetId"], edge["context"]] for edge in links
                      if edge["sourceId"] in remapped_members and edge["targetId"] in remapped_members)
        definition["transitionsSha256"] = digest(encoded(rows))
        root["id"] = mapping[old]
        root["content"] = encoded(definition)
        root_writes.append(root)
    require(nodes[149472]["content"] == candidate["members"]["149472"]["content"], "memorize placement changed")
    require(json.loads(nodes[149474]["content"])["input"]["filter"] == {"linkedto": [149468], "rootNodeId": 149467, "type": ["thought"]}, "thought recall namespace changed")
    member_writes = [nodes[key] for key in sorted(owned - ROOTS)]
    borrowed = [nodes[key] for key in sorted(set(nodes) - owned)]
    for node in member_writes + root_writes + borrowed:
        node["sha256"] = digest(node["content"])
    return {
        "state": "offline-fake-ids" if fake else "offline-allocated-ids-unqualified",
        "sourceMerge": MERGE,
        "candidateSha256": CANDIDATE_SHA256,
        "allocationMap": {str(key): mapping[key] for key in sorted(mapping)},
        "memberWrites": member_writes,
        "links": links,
        "rootWritesLast": root_writes,
        "borrowedMembers": borrowed,
        "externalNodes": candidate["externalNodes"],
        "expectedOwnerId": 3,
        "allocationMetadata": {"access": "Read, Write", "skipEmbedding": True},
        "borrowedMetadataGate": "fresh owner/access/namespace equality against Ops sourceMetadata; rootNodeId unobserved, do not infer",
        "memoryPlacement": {"access": 0, "anchor": 149468, "root": 149467, "type": "thought"},
        "rollbackSelectors": {"chat": 151111, "thought": 149466, "persona": PERSONA},
        "requiredGates": ["fresh-source-and-borrowed-hashes", "native-load-and-context-render", "independent-QA", "Ops-publication-release"],
    }


def main():
    """Write a local manifest from the exact merged candidate and a bounded ID receipt."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--candidate", type=Path, default=Path(__file__).resolve().parents[2] / "ai-core/workflows/persona-five-stages-candidate.json")
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--fake-ids", action="store_true", help="use deterministic 900000001+ IDs, never publish these")
    mode.add_argument("--allocation-map", type=Path, help="JSON object of all 25 old IDs to Ops-allocated IDs")
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    raw = args.candidate.read_bytes()
    require(hashlib.sha256(raw).hexdigest() == CANDIDATE_SHA256, "candidate differs from merged PR61")
    candidate = json.loads(raw)
    if args.fake_ids:
        mapping = {old: 900000001 + index for index, old in enumerate(sorted(allocation_ids(candidate)))}
    else:
        mapping = allocation_receipt(args.allocation_map.read_text(), allocation_ids(candidate))
    result = prepare(candidate, mapping, args.fake_ids)
    with args.output.open("x", encoding="utf-8") as output:
        json.dump(result, output, ensure_ascii=False, indent=2)
        output.write("\n")
    print(json.dumps({"state": result["state"], "ownedNodes": len(mapping), "edges": len(result["links"]), "nativeLoadRender": "unverified", "sha256": hashlib.sha256(args.output.read_bytes()).hexdigest()}))


if __name__ == "__main__":
    main()
