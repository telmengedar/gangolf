"""Chat publication tooling; designs: DiVoid #42016, #42109 and #42442."""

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

ATTEMPT2_CANDIDATE_SHA256 = "a284b7f7be197e54ca8dedaf26e2faf15ec5f3bf7ede2d2466624a8a6a8b178e"
ATTEMPT2_CANDIDATE_JSON_SHA256 = "0c05205e7133c3454bcdfbbed7c403c0f6d75e672784e2f3193f53ff95ae1ead"
ATTEMPT2_SOURCE_SHA256 = "05e99b55a511330ed7ea9732249492d3666633d93b9c651ecacefde228b40bdc"
ATTEMPT2_NORMALIZED_SOURCE_SHA256 = "8f75cb57854e847996611b42014144e4ff6bbb2f56af0cf441f6be29f7b4ab6e"
ATTEMPT2_SOURCE_JSON_SHA256 = "ba4c5c98e714269e7d5c1048f83ebcf41fa01b4758b8833dbf112d63145bed7f"

DIRECT_CANDIDATE_SHA256 = "a3448305336875af7b97ee88c9c917f1d7470b8ba3bbfe61d64709f1bf0c7fea"
DIRECT_CANDIDATE_JSON_SHA256 = "84d8ad768cae58960f35888057457848bda29950975ab0bdf79b45c3a2bf6765"
DIRECT_SOURCE_SHA256 = "979884d8ea1e4bb2266957790d93d118529e3781953ac85febb5726e56257771"
DIRECT_SOURCE_JSON_SHA256 = "f583835e6adc5031684d6d1b2cbc53e2c57d0e01d56a630d4bc083574fb99c0d"
DIRECT_SNAPSHOT_SHA256 = "0cb9aef9b44541abe4fb323800b3eeaa237e5e37036b46b117d3d9baa8b623f1"
DIRECT_SNAPSHOT_JSON_SHA256 = "3d0b99aa84b23bfc3164b1d97c49ba46078ad0dfad441d6ee3e1f1017f7f8996"
TRANSCRIPT_CANDIDATE_SHA256 = "cf9a530e02e19d53b48176eda731ca7c5fbc97131dc297f75fe8044864a894f0"
TRANSCRIPT_CANDIDATE_JSON_SHA256 = "68dc0f1c6d864ec9f3abac777df7b2d6cd0a68cbb79e7f9c50d624ff3cb7e997"
DIRECT_RETAINED_IDS = frozenset((
    148925, 149467, 149468, 149471, 149472, 151112, 151113, 151115, 151125, 151128,
    151528, 151531, 151532, 151536, 151537, 151538, 151539, 151540, 151541, 151542,
    151543, 151544, 151545, 151546, 151547, 151548, 151549, 151550, 151551, 151552,
    151553, 151554, 151555, 151556, 151557, 151558, 151559, 151560, 151561, 151562,
    151563, 151564, 151565, 151566, 151567, 151568, 151569, 151570, 151571, 151572,
    151573, 151574, 151575, 151589, 151590, 151591, 151592, 151593, 151594, 151595,
    151596, 151597, 151598, 151599, 151600, 151606, 152800, 152801, 152802, 152803,
    152804, 152805, 152806, 152807, 152808, 152809, 152810, 152811, 152812, 152813,
    152814, 152815, 152816, 152817, 152818, 152819, 152820, 152821, 152822, 152823,
    152824, 153055, 153056, 153057, 153058, 153059, 153060, 153061, 153062, 153063,
    153228, 153229, 153230, 153231, 153232, 153233, 153234, 153235, 153236, 153237,
    153238, 153239, 153240, 153241, 153242, 153243, 153244,
))


def family(candidate):
    """Return the admitted family number; reject every unpinned candidate."""
    checksum = digest(encoded(candidate))
    checksums = (CANDIDATE_JSON_SHA256, ATTEMPT2_CANDIDATE_JSON_SHA256, DIRECT_CANDIDATE_JSON_SHA256,
                 TRANSCRIPT_CANDIDATE_JSON_SHA256)
    require(checksum in checksums, "candidate changed")
    return checksums.index(checksum) + 1


def positive_id(value):
    """Keep Python booleans and out-of-range integers out of native identities."""
    return type(value) is int and 0 < value <= 2**63 - 1


def receipt(raw, owned=OWNED):
    """Reject duplicate properties and aliases before converting canonical keys."""
    value = strict_json(raw)
    require(type(value) is dict and set(value) == {str(key) for key in owned},
            "allocation receipt must contain exactly the canonical owned keys")
    return {int(key): item for key, item in value.items()}


def transition_hash(links):
    """Hash exact native context strings, including reference edges."""
    return digest(encoded(sorted([edge['sourceId'], edge['targetId'], edge['context']]
                                 for edge in links)))


def source_view(source):
    """Return public row lists from a pinned raw or normalized source."""
    checksum = digest(encoded(source))
    require(checksum in {SOURCE_JSON_SHA256, NORMALIZED_SOURCE_JSON_SHA256,
                         ATTEMPT2_SOURCE_SHA256, ATTEMPT2_SOURCE_JSON_SHA256,
                         DIRECT_SOURCE_JSON_SHA256, DIRECT_SNAPSHOT_JSON_SHA256}, 'source snapshot changed')
    if checksum in {SOURCE_JSON_SHA256, ATTEMPT2_SOURCE_SHA256, DIRECT_SNAPSHOT_JSON_SHA256}:
        return source
    result = {'roots': list(source['roots'].values()), 'members': list(source['members'].values()),
              'externalNodes': source['externalNodes']}
    if 'unchangedThought' in source['artifact']:
        result['thoughtBaseline'] = source['artifact']['unchangedThought']
    return result


def check_inputs(candidate, source):
    """Bind allocation to the owner-authored candidate and qualified public source."""
    attempt = family(candidate)
    expected_sources = ({SOURCE_JSON_SHA256, NORMALIZED_SOURCE_JSON_SHA256} if attempt == 1 else
                        {ATTEMPT2_SOURCE_SHA256, ATTEMPT2_SOURCE_JSON_SHA256} if attempt == 2 else
                        {DIRECT_SOURCE_JSON_SHA256, DIRECT_SNAPSHOT_JSON_SHA256})
    require(digest(encoded(source)) in expected_sources, "source does not match candidate family")
    source = source_view(source)
    artifact = candidate['artifact']
    owned, borrowed = set(artifact['ownedNodeIds']), set(artifact['borrowedMemberIds'])
    root = next(iter(candidate['roots'].values()))['id']
    require(len(owned) == ({1: 17, 2: 15, 3: 5, 4: 5}[attempt]) and
            len(borrowed) == ({1: 6, 2: 8, 3: 1, 4: 1}[attempt]) and not owned & borrowed,
            "ownership partition changed")
    require(set(candidate['roots']) == {str(root)} and root in owned, "chat root changed")
    require(set(candidate['members']) == {str(key) for key in (owned - {root}) | borrowed},
            "member identity union changed")
    require(candidate['externalNodes'] == source['externalNodes'] and
            {row['id'] for row in candidate['externalNodes']} == EXTERNAL and
            all('content' not in row for row in candidate['externalNodes']),
            "private external metadata changed")
    originals = {row['id']: row for row in source['members'] + source['roots']}
    for key in borrowed:
        require(candidate['members'][str(key)] == originals[key], "borrowed definition changed")
    if attempt == 1:
        require(artifact['unchangedThought'] == source['thoughtBaseline'], "thought baseline changed")
    for key, row in {**candidate['members'], **candidate['roots']}.items():
        require(str(row['id']) == key and positive_id(row['id']), "noncanonical node identity")
        require(row['ownerId'] == 3 and row['access'] == 'Read, Write', "node protection changed")
        require(digest(row['content']) == row['sha256'] and
                len(row['content'].encode()) == row['bytes'], "body hash or length changed")
    require(len(candidate['links']) == (4 if attempt >= 3 else 27), "edge count changed")
    for edge in candidate['links']:
        require(type(edge['context']) is str and edge['linkType'] == 'Unidirectional',
                "native edge representation changed")
        strict_json(edge['context'])
        require(edge['sourceId'] in owned or edge['targetId'] in owned,
                "borrowed edge write forbidden")
    definition = strict_json(candidate['roots'][str(root)]['content'])
    hashes = {row['id']: row.get('sha256', row.get('declaredMemberSha256'))
              for row in list(candidate['members'].values()) + candidate['externalNodes']}
    require(len(definition['members']) == (6 if attempt >= 3 else 23) and
            {item['id'] for item in definition['members']} == set(map(int, candidate['members'])) | {148925},
            "root member union changed")
    require(all(item['sha256'] == hashes[item['id']] for item in definition['members']) and
            definition['transitionsSha256'] == transition_hash(candidate['links']), "native source pins changed")
    return originals, source


def retained_ids(directory):
    """Read both exact pinned public source files; refuse missing or changed resources."""
    reserved = EXTERNAL | {ROOT, 152812, 152800, 153055}
    for attempt, checksum in ((1, NORMALIZED_SOURCE_SHA256), (2, ATTEMPT2_NORMALIZED_SOURCE_SHA256)):
        raw = (Path(directory) / f'chat-robustness-attempt{attempt}-source.json').read_bytes().decode('utf-8')
        require(digest(raw) == checksum, 'retention source raw bytes changed')
        source = source_view(strict_json(raw))
        reserved |= {row['id'] for row in source['members'] + source['roots'] + source['externalNodes']}
        if attempt == 1:
            reserved |= {row['id'] for row in source['thoughtBaseline']['memberPins']}
    return reserved


def check_mapping(mapping, source, owned=OWNED, borrowed=BORROWED,
                  retention_directory=DEFAULT_CANDIDATE.parent, additional_reserved=frozenset()):
    """Require injective disjoint IDs; retention_directory must contain both pinned sources."""
    require(set(mapping) == owned and all(type(key) is int for key in mapping),
            "allocation must cover exactly the integer owned keys")
    require(all(positive_id(value) for value in mapping.values()), "IDs must be positive int64 values")
    reserved = owned | borrowed | retained_ids(retention_directory) | additional_reserved
    reserved |= {row['id'] for row in source['members'] + source['roots']}
    require(len(set(mapping.values())) == len(owned) and not (set(mapping.values()) & reserved),
            "allocated IDs collide with each other or retained identities")


def prepare(candidate, source, mapping, fake=False, retention_directory=DEFAULT_CANDIDATE.parent):
    """Remap owned payloads; retention_directory must contain both pinned source files."""
    originals, source = check_inputs(candidate, source)
    attempt = family(candidate)
    owned = set(candidate['artifact']['ownedNodeIds'])
    borrowed = set(candidate['artifact']['borrowedMemberIds'])
    root_id = next(iter(candidate['roots'].values()))['id']
    selected = candidate['artifact'].get('selectedRootId')
    if attempt == 4:
        reserved = DIRECT_RETAINED_IDS | set(range(selected, selected + 5))
    else:
        reserved = DIRECT_RETAINED_IDS if attempt == 3 else frozenset()
    check_mapping(mapping, source, owned, borrowed, retention_directory, reserved)
    envelope = copy.deepcopy(candidate)
    members = {}
    for key, original in candidate['members'].items():
        old = int(key)
        row = copy.deepcopy(original)
        if old in owned:
            row['id'] = mapping[old]
            if row['type'] == 'process-step':
                row['content'] = remap_step(row['content'], mapping)
            row.update(sha256=digest(row['content']), bytes=len(row['content'].encode()))
        members[str(row['id'])] = row
    links = copy.deepcopy(candidate['links'])
    for edge in links:
        for field in ('sourceId', 'targetId'):
            edge[field] = mapping.get(edge[field], edge[field])
    root = copy.deepcopy(candidate['roots'][str(root_id)])
    definition = strict_json(root['content'])
    hashes = {row['id']: row.get('sha256', row.get('declaredMemberSha256'))
              for row in list(members.values()) + candidate['externalNodes']}
    definition['entry'] = mapping[definition['entry']]
    if definition.get('exception'):
        definition['exception'] = mapping[definition['exception']]
    for item in definition['members']:
        item['id'] = mapping.get(item['id'], item['id'])
        item['sha256'] = hashes[item['id']]
    definition['transitionsSha256'] = transition_hash(links)
    root.update(id=mapping[root_id], content=encoded(definition))
    root.update(sha256=digest(root['content']), bytes=len(root['content'].encode()))
    envelope.update(roots={str(root['id']): root}, members=members, links=links)
    artifact = envelope['artifact']
    artifact.update(ownedNodeIds=sorted(mapping.values()),
                    state='offline-remapped-unqualified', sourceIdsMustNotBeOverwritten=True)
    for field in ('newNodeKeys', 'sourceToCandidateIds'):
        if field in artifact:
            artifact[field] = {key: mapping[value] for key, value in artifact[field].items()}
    result = {
        'state': 'offline-fake-ids' if fake else 'offline-allocated-ids-unqualified',
        'candidateSha256': {1: CANDIDATE_SHA256, 2: ATTEMPT2_CANDIDATE_SHA256, 3: DIRECT_CANDIDATE_SHA256,
                            4: TRANSCRIPT_CANDIDATE_SHA256}[attempt],
        'sourceSnapshotSha256': {1: SOURCE_SHA256, 2: ATTEMPT2_SOURCE_SHA256, 3: DIRECT_SNAPSHOT_SHA256, 4: DIRECT_SNAPSHOT_SHA256}[attempt],
        'allocationMap': {str(key): mapping[key] for key in sorted(mapping)},
        'memberWrites': [members[str(mapping[key])] for key in sorted(owned - {root_id})],
        'links': links, 'rootWritesLast': [root],
        'borrowedMembers': [members[str(key)] for key in sorted(borrowed)],
        'externalNodes': copy.deepcopy(candidate['externalNodes']), 'backendEnvelope': envelope,
        'sourcePins': [{key: row[key] for key in ('id', 'bytes', 'sha256', 'declaredMemberSha256',
                                                        'freshBodyHashVerified') if key in row and
                         (attempt != 1 or key in {'id', 'bytes', 'sha256'})}
                       for row in list(originals.values()) + source['externalNodes']],
        'expectedOwnerId': 3, 'allocationMetadata': {'access': 'Read, Write', 'skipEmbedding': True},
        'rollbackSelectors': {'chat': selected or candidate['artifact']['sourceRootId'],
                              'thought': 153055, 'persona': 148925},
        'retainedRollbackRoots': ([ROOT, 152812, 152800] if attempt == 1 else
                                  [candidate['artifact']['sourceRootId'], ROOT, 152812, 152800] if attempt == 2 else
                                  [153229, 152812, 152800] if attempt == 3 else
                                  [selected, 153229, 152812, 152800]),
        'requiredGates': ['fresh-source-and-borrowed-pins', 'native-full-Engine-fake',
                          'actual-ID-native-repeat-before-root', 'independent-QA', 'Ops-publication-release'],
    }
    return result


def write_manifest(path, result):
    """Create a protected new local artifact, refusing overwrite or symlink targets."""
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, 'w', encoding='utf-8') as output:
        output.write(json.dumps(result, ensure_ascii=False, indent=2) + '\n')


def validate_manifest(candidate, source, result, retention_directory=DEFAULT_CANDIDATE.parent):
    """Reject remap drift; retention_directory must contain both pinned source files."""
    family(candidate)
    mapping = receipt(encoded(result['allocationMap']), set(candidate['artifact']['ownedNodeIds']))
    require(result['state'] in {'offline-fake-ids', 'offline-allocated-ids-unqualified'},
            'manifest state changed')
    expected = prepare(candidate, source, mapping, result['state'] == 'offline-fake-ids', retention_directory)
    require(result == expected, 'manifest differs from exact candidate remap')


def main():
    """Read exact owner inputs and emit only a new local preparation manifest."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--candidate', type=Path, default=DEFAULT_CANDIDATE)
    parser.add_argument('--source', type=Path, help='raw Ops snapshot or pinned repository source; defaults beside candidate')
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument('--fake-ids', action='store_true')
    mode.add_argument('--allocation-map', type=Path)
    parser.add_argument('--retention-directory', type=Path, default=DEFAULT_CANDIDATE.parent,
                        help='directory containing both pinned repository source fixtures')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    candidate_raw = args.candidate.read_bytes().decode('utf-8')
    candidate = strict_json(candidate_raw)
    attempt = family(candidate)
    owned = set(candidate['artifact']['ownedNodeIds'])
    source_path = args.source or args.candidate.with_name(
        'chat-direct-reply-source.json' if attempt >= 3 else f'chat-robustness-attempt{attempt}-source.json')
    source_raw = source_path.read_bytes().decode('utf-8')
    require(digest(candidate_raw) == {1: CANDIDATE_SHA256, 2: ATTEMPT2_CANDIDATE_SHA256, 3: DIRECT_CANDIDATE_SHA256,
                            4: TRANSCRIPT_CANDIDATE_SHA256}[attempt],
            'candidate raw bytes changed')
    require(digest(source_raw) in ({SOURCE_SHA256, NORMALIZED_SOURCE_SHA256} if attempt == 1 else
                                 {ATTEMPT2_SOURCE_SHA256, ATTEMPT2_NORMALIZED_SOURCE_SHA256} if attempt == 2 else
                                 {DIRECT_SOURCE_SHA256, DIRECT_SNAPSHOT_SHA256}),
            'source raw bytes changed')
    candidate, source = strict_json(candidate_raw), strict_json(source_raw)
    mapping = ({old: 920000001 + index for index, old in enumerate(sorted(owned))}
               if args.fake_ids else receipt(args.allocation_map.read_text(encoding='utf-8'), owned))
    result = prepare(candidate, source, mapping, args.fake_ids, args.retention_directory)
    write_manifest(args.output, result)
    print(json.dumps({'ownedNodes': len(mapping), 'members': len(strict_json(result['rootWritesLast'][0]['content'])['members']), 'edges': len(result['links']),
                      'sha256': digest(args.output.read_text(encoding='utf-8')),
                      'nativeQualification': 'unverified', 'state': result['state']}))


if __name__ == '__main__':
    main()
