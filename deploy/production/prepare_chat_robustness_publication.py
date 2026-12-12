"""Prepare Attempt1 root-last payloads offline, without allocating or publishing.

Use --candidate and --source for the qualified public inputs. --fake-ids creates
deterministic qualification IDs; --allocation-map consumes an exact Ops receipt.
backendEnvelope is the native helper input; external bodies stay metadata-only.
"""

import argparse
import copy
import json
import os
from pathlib import Path

from prepare_persona_publication import digest, encoded, remap_step, require
from prepare_qwen4_publication import strict_json


CANDIDATE_SHA256 = "72394791d65d45c8f3cba470ccf382a9a089fa645c2247f39bed21212cdba7f0"
CANDIDATE_JSON_SHA256 = "d60a031547a32fb783811310c9dc8f79e73152e5282f6b5fadfd576b9489c7cc"
SOURCE_SHA256 = "74125058306714e7a2ef3a28b0230165db129d83da1ba980535f6a7e6a964c45"
SOURCE_JSON_SHA256 = "e49c913c2f57bc12291fe9801c358d34160cd8cd85d9812d19bff15f4fb8bf48"
NORMALIZED_SOURCE_SHA256 = "257375c82daa49ba2b66dba170178a4432231160c5cdc67cdb672d7414cdaf7d"
NORMALIZED_SOURCE_JSON_SHA256 = "2a74b10d9f7ed4f2a88afb73cc0efcb17167cf60d77d48fba7eacce72e1bcba9"
ROOT = 153064
OWNED = {151125, ROOT, *range(153065, 153075), *range(900419320001, 900419320006)}
BORROWED = {151112, 151113, 151115, 151128, 152813, 152823}
EXTERNAL = {148925, 149467, 149468}
DEFAULT_CANDIDATE = Path(__file__).resolve().parents[2] / "ai-core/workflows/chat-robustness-attempt1-candidate.json"


def positive_id(value):
    """Keep Python booleans and out-of-range integers out of native identities."""
    return type(value) is int and 0 < value <= 2**63 - 1


def receipt(raw):
    """Reject duplicate properties and aliases before converting canonical keys."""
    value = strict_json(raw)
    require(type(value) is dict and set(value) == {str(key) for key in OWNED},
            "allocation receipt must contain exactly 17 canonical owned keys")
    return {int(key): item for key, item in value.items()}


def transition_hash(links):
    """Hash exact native context strings, including reference edges."""
    return digest(encoded(sorted([edge['sourceId'], edge['targetId'], edge['context']]
                                 for edge in links)))


def source_view(source):
    """Accept only the two exact owner-qualified representations of one source."""
    checksum = digest(encoded(source))
    require(checksum in {SOURCE_JSON_SHA256, NORMALIZED_SOURCE_JSON_SHA256}, 'source snapshot changed')
    if checksum == SOURCE_JSON_SHA256:
        return source
    return {'roots': list(source['roots'].values()), 'members': list(source['members'].values()),
            'externalNodes': source['externalNodes'],
            'thoughtBaseline': source['artifact']['unchangedThought']}


def check_inputs(candidate, source):
    """Bind allocation to the owner-authored candidate and qualified public source."""
    require(digest(encoded(candidate)) == CANDIDATE_JSON_SHA256, "candidate changed")
    source = source_view(source)
    artifact = candidate['artifact']
    require(set(artifact['ownedNodeIds']) == OWNED and len(artifact['ownedNodeIds']) == 17,
            "owned declaration changed")
    require(set(artifact['borrowedMemberIds']) == BORROWED, "borrowed declaration changed")
    require(set(candidate['roots']) == {str(ROOT)}, "chat root changed")
    require(set(candidate['members']) == {str(key) for key in (OWNED - {ROOT}) | BORROWED},
            "member identity union changed")
    require(candidate['externalNodes'] == source['externalNodes'] and
            {row['id'] for row in candidate['externalNodes']} == EXTERNAL and
            all('content' not in row for row in candidate['externalNodes']),
            "private external metadata changed")
    originals = {row['id']: row for row in source['members'] + source['roots']}
    for key in BORROWED:
        require(candidate['members'][str(key)] == originals[key], "borrowed definition changed")
    require(artifact['unchangedThought'] == source['thoughtBaseline'], "thought baseline changed")
    for key, row in {**candidate['members'], **candidate['roots']}.items():
        require(str(row['id']) == key and positive_id(row['id']), "noncanonical node identity")
        require(row['ownerId'] == 3 and row['access'] == 'Read, Write', "node protection changed")
        require(digest(row['content']) == row['sha256'] and
                len(row['content'].encode()) == row['bytes'], "body hash or length changed")
    require(len(candidate['links']) == 27, "edge count changed")
    for edge in candidate['links']:
        require(type(edge['context']) is str and edge['linkType'] == 'Unidirectional',
                "native edge representation changed")
        strict_json(edge['context'])
        require(edge['sourceId'] in OWNED or edge['targetId'] in OWNED,
                "borrowed edge write forbidden")
    definition = strict_json(candidate['roots'][str(ROOT)]['content'])
    hashes = {row['id']: row['sha256'] for row in list(candidate['members'].values()) + candidate['externalNodes']}
    require(len(definition['members']) == 23 and
            {item['id'] for item in definition['members']} == set(map(int, candidate['members'])) | {148925},
            "root member union changed")
    require(all(item['sha256'] == hashes[item['id']] for item in definition['members']) and
            definition['transitionsSha256'] == transition_hash(candidate['links']), "native source pins changed")
    return originals, source


def check_mapping(mapping, source):
    """Require a complete injective allocation disjoint from every retained identity."""
    require(set(mapping) == OWNED and all(type(key) is int for key in mapping),
            "allocation must cover exactly 17 integer owned keys")
    require(all(positive_id(value) for value in mapping.values()), "IDs must be positive int64 values")
    reserved = OWNED | BORROWED | EXTERNAL | {152812, 152800, 153055}
    reserved |= {row['id'] for row in source['thoughtBaseline']['memberPins']}
    reserved |= {row['id'] for row in source['members'] + source['roots']}
    require(len(set(mapping.values())) == 17 and not (set(mapping.values()) & reserved),
            "allocated IDs collide with each other or retained identities")


def prepare(candidate, source, mapping, fake=False):
    """Remap owned payloads and recompute all native pins, preserving semantic bytes."""
    originals, source = check_inputs(candidate, source)
    check_mapping(mapping, source)
    envelope = copy.deepcopy(candidate)
    members = {}
    for key, original in candidate['members'].items():
        old = int(key)
        row = copy.deepcopy(original)
        if old in OWNED:
            row['id'] = mapping[old]
            if row['type'] == 'process-step':
                row['content'] = remap_step(row['content'], mapping)
            row.update(sha256=digest(row['content']), bytes=len(row['content'].encode()))
        members[str(row['id'])] = row
    links = copy.deepcopy(candidate['links'])
    for edge in links:
        for field in ('sourceId', 'targetId'):
            edge[field] = mapping.get(edge[field], edge[field])
    root = copy.deepcopy(candidate['roots'][str(ROOT)])
    definition = strict_json(root['content'])
    hashes = {row['id']: row['sha256'] for row in list(members.values()) + candidate['externalNodes']}
    definition['entry'] = mapping[definition['entry']]
    if definition.get('exception'):
        definition['exception'] = mapping[definition['exception']]
    for item in definition['members']:
        item['id'] = mapping.get(item['id'], item['id'])
        item['sha256'] = hashes[item['id']]
    definition['transitionsSha256'] = transition_hash(links)
    root.update(id=mapping[ROOT], content=encoded(definition))
    root.update(sha256=digest(root['content']), bytes=len(root['content'].encode()))
    envelope.update(roots={str(root['id']): root}, members=members, links=links)
    artifact = envelope['artifact']
    artifact.update(ownedNodeIds=sorted(mapping.values()),
                    state='offline-remapped-unqualified', sourceIdsMustNotBeOverwritten=True)
    artifact['newNodeKeys'] = {key: mapping[value] for key, value in artifact['newNodeKeys'].items()}
    result = {
        'state': 'offline-fake-ids' if fake else 'offline-allocated-ids-unqualified',
        'candidateSha256': CANDIDATE_SHA256, 'sourceSnapshotSha256': SOURCE_SHA256,
        'allocationMap': {str(key): mapping[key] for key in sorted(mapping)},
        'memberWrites': [members[str(mapping[key])] for key in sorted(OWNED - {ROOT})],
        'links': links, 'rootWritesLast': [root],
        'borrowedMembers': [members[str(key)] for key in sorted(BORROWED)],
        'externalNodes': copy.deepcopy(candidate['externalNodes']), 'backendEnvelope': envelope,
        'sourcePins': [{key: row[key] for key in ('id', 'bytes', 'sha256')}
                       for row in list(originals.values()) + source['externalNodes']],
        'expectedOwnerId': 3, 'allocationMetadata': {'access': 'Read, Write', 'skipEmbedding': True},
        'rollbackSelectors': {'chat': ROOT, 'thought': 153055, 'persona': 148925},
        'retainedRollbackRoots': [ROOT, 152812, 152800],
        'requiredGates': ['fresh-source-and-borrowed-pins', 'native-full-Engine-fake',
                          'actual-ID-native-repeat-before-root', 'independent-QA', 'Ops-publication-release'],
    }
    return result


def write_manifest(path, result):
    """Create a protected new local artifact, refusing overwrite or symlink targets."""
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, 'w', encoding='utf-8') as output:
        output.write(json.dumps(result, ensure_ascii=False, indent=2) + '\n')


def validate_manifest(candidate, source, result):
    """Reject payload or custody drift against the complete deterministic remap."""
    mapping = receipt(encoded(result['allocationMap']))
    require(result['state'] in {'offline-fake-ids', 'offline-allocated-ids-unqualified'},
            'manifest state changed')
    expected = prepare(candidate, source, mapping, result['state'] == 'offline-fake-ids')
    require(result == expected, 'manifest differs from exact candidate remap')


def main():
    """Read exact owner inputs and emit only a new local preparation manifest."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--candidate', type=Path, default=DEFAULT_CANDIDATE)
    parser.add_argument('--source', type=Path, help='raw Ops snapshot or pinned repository source; defaults beside candidate')
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument('--fake-ids', action='store_true')
    mode.add_argument('--allocation-map', type=Path)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    candidate_raw = args.candidate.read_bytes().decode('utf-8')
    source_path = args.source or args.candidate.with_name('chat-robustness-attempt1-source.json')
    source_raw = source_path.read_bytes().decode('utf-8')
    require(digest(candidate_raw) == CANDIDATE_SHA256, 'candidate raw bytes changed')
    require(digest(source_raw) in {SOURCE_SHA256, NORMALIZED_SOURCE_SHA256}, 'source raw bytes changed')
    candidate, source = strict_json(candidate_raw), strict_json(source_raw)
    mapping = ({old: 920000001 + index for index, old in enumerate(sorted(OWNED))}
               if args.fake_ids else receipt(args.allocation_map.read_text(encoding='utf-8')))
    result = prepare(candidate, source, mapping, args.fake_ids)
    write_manifest(args.output, result)
    print(json.dumps({'ownedNodes': len(mapping), 'members': 23, 'edges': len(result['links']),
                      'sha256': digest(args.output.read_text(encoding='utf-8')),
                      'nativeQualification': 'unverified', 'state': result['state']}))


if __name__ == '__main__':
    main()
