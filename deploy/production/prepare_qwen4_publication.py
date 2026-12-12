"""Prepare the isolated task41820 model variants offline; no allocation or publication.

Use --fake-ids for native qualification or --allocation-map for an exact Ops receipt.
The three external bodies remain metadata-only; native validation owns their RAM feed.
"""

import argparse
import copy
import json
from pathlib import Path

from prepare_persona_publication import digest, encoded, remap_step, require


BASE = "9f064d8532964eebca66f103caa37e5a4041527d"
SOURCE_SHA256 = "07ba58910b023871ccbce1b5de27cb5695f9cdbcbe8b513c23fb5fea9bf20ea9"
SOURCE_JSON_SHA256 = "44d70d8bf1ee1969ad73263e89d0757a888e35d535c9e2d927865c2d3b38735e"
SOURCE = Path(__file__).resolve().parents[2] / "ai-core/workflows/qwen4-source-snapshot.json"
MODEL = "qwen4:35b-a3b-q4_K_M"
ROOTS = {152800, 152812}
STEPS = set(range(152803, 152809)) | {152810, 152811} | set(range(152814, 152823)) | {152824}
OWNED = ROOTS | STEPS
JUDGEMENTS = {152803, 152805, 152810, 152815, 152817, 152820, 152822}


def strict_json(raw):
    """Reject duplicate properties before any dictionary or ID conversion."""
    def unique(pairs):
        require(len({key for key, _ in pairs}) == len(pairs), "duplicate JSON key")
        return dict(pairs)

    return json.loads(raw, object_pairs_hook=unique)


def receipt(raw):
    """Accept only the complete canonical twenty-source-ID allocation receipt."""
    result = strict_json(raw)
    require(isinstance(result, dict) and set(result) == {str(key) for key in OWNED},
            "allocation receipt must contain exactly 20 canonical source ID keys")
    return {int(key): value for key, value in result.items()}


def source_nodes(source):
    """Bind preparation to the exact fresh owner-qualified sanitized snapshot."""
    require(digest(encoded(source)) == SOURCE_JSON_SHA256, "source snapshot changed")
    return {row["id"]: row for row in source["nodes"]}


def check_mapping(mapping, all_source):
    """Refuse aliases, incomplete maps, invalid IDs and every source collision."""
    require(set(mapping) == OWNED and all(type(key) is int for key in mapping),
            "allocation must cover exactly 20 owned source IDs")
    require(all(type(value) is int and 0 < value <= 2**63 - 1 for value in mapping.values()),
            "allocated IDs must be positive int64 values")
    require(len(set(mapping.values())) == 20 and not (set(mapping.values()) & all_source),
            "allocated IDs must be unique and disjoint from all 35 source IDs")


def transition_hash(links, members):
    """Hash native directed reference and transition rows for one member set."""
    rows = sorted([edge["sourceId"], edge["targetId"], edge["context"]] for edge in links
                  if edge["sourceId"] in members and edge["targetId"] in members)
    return digest(encoded(rows))


def validate_manifest(source, result):
    """Check inverse semantic preservation, exact edges, hashes and ownership split."""
    originals = source_nodes(source)
    external = {row["id"]: row for row in source["externalNodes"]}
    mapping = receipt(encoded(result["allocationMap"]))
    check_mapping(mapping, set(originals) | set(external))
    inverse = {new: old for old, new in mapping.items()}
    rows = result["memberWrites"] + result["rootWritesLast"]
    require({row["id"] for row in result["memberWrites"]} == {mapping[key] for key in STEPS}
            and len(result["memberWrites"]) == 18, "owned member split changed")
    require({row["id"] for row in result["rootWritesLast"]} == {mapping[key] for key in ROOTS}
            and len(result["rootWritesLast"]) == 2, "roots must be distinct and last")
    require(result["borrowedMembers"] == [originals[key] for key in sorted(set(originals) - OWNED)]
            and result["externalNodes"] == source["externalNodes"], "borrowed nodes changed")
    require(result["memoryPlacement"] == {"access": 0, "anchor": 149468, "root": 149467, "type": "thought"},
            "memory placement changed")
    hashes = {row["id"]: row["sha256"] for row in rows + result["borrowedMembers"] + result["externalNodes"]}
    expected_edges = copy.deepcopy(source["links"])
    for edge in expected_edges:
        require(edge["sourceId"] in OWNED or edge["targetId"] in OWNED, "borrowed edge write forbidden")
        require(edge["linkType"] == "Unidirectional", "native edge direction changed")
        for field in ("sourceId", "targetId"):
            edge[field] = mapping.get(edge[field], edge[field])
    require(sorted(map(encoded, result["links"])) == sorted(map(encoded, expected_edges)),
            "exact forward edge remap changed")
    for row in rows:
        old = inverse[row["id"]]
        original = originals[old]
        require({key: value for key, value in row.items() if key not in {"id", "content", "bytes", "sha256"}}
                == {key: value for key, value in original.items() if key not in {"id", "content", "bytes", "sha256"}},
                "node metadata changed")
        require(row["sha256"] == digest(row["content"]) and row["bytes"] == len(row["content"].encode()),
                "candidate content hash or size changed")
        before = json.loads(original["content"])
        after = json.loads(row["content"])
        if old in STEPS:
            after = json.loads(remap_step(row["content"], inverse))
            if old in JUDGEMENTS:
                require(after.pop("model", None) == MODEL, "judgement model pin changed")
            require(after == before, "non-model step semantics changed")
        else:
            members = {member["id"] for member in after["members"]}
            require(after["transitionsSha256"] == transition_hash(result["links"], members),
                    "native edge digest changed")
            after["entry"] = inverse[after["entry"]]
            if after.get("exception"):
                after["exception"] = inverse[after["exception"]]
            for member in after["members"]:
                require(member["sha256"] == hashes[member["id"]], "member hash changed")
                member["id"] = inverse.get(member["id"], member["id"])
                member["sha256"] = next(m["sha256"] for m in before["members"] if m["id"] == member["id"])
            after["transitionsSha256"] = before["transitionsSha256"]
            require(after == before, "non-remap root semantics changed")


def prepare(source, mapping, fake=False):
    """Produce eighteen member writes and two final root writes, without effects."""
    originals = source_nodes(source)
    external = {row["id"]: row for row in source["externalNodes"]}
    check_mapping(mapping, set(originals) | set(external))
    nodes = copy.deepcopy(originals)
    for old in STEPS:
        step = json.loads(remap_step(originals[old]["content"], mapping))
        if old in JUDGEMENTS:
            require(step["kind"] == "judgement" and "model" not in step and "thinking" not in step,
                    "source judgement model or thinking changed")
            step["model"] = MODEL
        nodes[old].update(id=mapping[old], content=encoded(step))
        nodes[old].update(sha256=digest(nodes[old]["content"]), bytes=len(nodes[old]["content"].encode()))
    links = copy.deepcopy(source["links"])
    for edge in links:
        for field in ("sourceId", "targetId"):
            edge[field] = mapping.get(edge[field], edge[field])
    for old in ROOTS:
        definition = json.loads(originals[old]["content"])
        definition["entry"] = mapping[definition["entry"]]
        if definition.get("exception"):
            definition["exception"] = mapping[definition["exception"]]
        for member in definition["members"]:
            member_id = member["id"]
            member["id"] = mapping.get(member_id, member_id)
            member["sha256"] = (nodes.get(member_id) or external[member_id])["sha256"]
        definition["transitionsSha256"] = transition_hash(links, {m["id"] for m in definition["members"]})
        nodes[old].update(id=mapping[old], content=encoded(definition))
        nodes[old].update(sha256=digest(nodes[old]["content"]), bytes=len(nodes[old]["content"].encode()))
    result = {
        "state": "offline-fake-ids" if fake else "offline-allocated-ids-unqualified",
        "sourceMerge": BASE,
        "sourceSnapshotSha256": SOURCE_SHA256,
        "model": MODEL,
        "allocationMap": {str(key): mapping[key] for key in sorted(mapping)},
        "memberWrites": [nodes[key] for key in sorted(STEPS)],
        "links": links,
        "rootWritesLast": [nodes[key] for key in sorted(ROOTS)],
        "borrowedMembers": [nodes[key] for key in sorted(set(nodes) - OWNED)],
        "externalNodes": copy.deepcopy(source["externalNodes"]),
        "sourcePins": [{key: row[key] for key in ("id", "sha256", "bytes")} for row in source["nodes"] + source["externalNodes"]],
        "expectedOwnerId": 3,
        "allocationMetadata": {"access": "Read, Write", "skipEmbedding": True},
        "memoryPlacement": {"access": 0, "anchor": 149468, "root": 149467, "type": "thought"},
        "rollbackSelectors": {"chat": 152812, "thought": 152800, "persona": 148925},
        "requiredGates": ["fresh-source-and-borrowed-pins", "current-native-load-render-model-selector",
                          "independent-QA", "Ops-publication-release"],
    }
    validate_manifest(source, result)
    return result


def main():
    """Write a new local manifest from the pinned export and strict ID receipt."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, default=SOURCE)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--fake-ids", action="store_true")
    mode.add_argument("--allocation-map", type=Path)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    raw = args.source.read_bytes()
    require(digest(raw.decode("utf-8")) == SOURCE_SHA256, "source bytes differ from qualified snapshot")
    source = strict_json(raw)
    mapping = ({old: 910000001 + index for index, old in enumerate(sorted(OWNED))} if args.fake_ids
               else receipt(args.allocation_map.read_text(encoding="utf-8")))
    result = prepare(source, mapping, args.fake_ids)
    with args.output.open("x", encoding="utf-8") as output:
        output.write(json.dumps(result, ensure_ascii=False, indent=2) + "\n")
    print(json.dumps({"state": result["state"], "ownedNodes": 20, "edges": len(result["links"]),
                      "nativeQualification": "unverified", "sha256": digest(args.output.read_text(encoding="utf-8"))}))


if __name__ == "__main__":
    main()
