"""Chat publication checks; designs: DiVoid #42017, #42109 and #42442."""

import argparse
import copy
import json
import os
from pathlib import Path
import stat
import subprocess
import sys
import tempfile
import unittest

import prepare_chat_robustness_publication as pub


class PublicationTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.candidate_path = Path(os.environ.get('ATTEMPT1_CANDIDATE', pub.DEFAULT_CANDIDATE))
        cls.source_path = Path(os.environ.get('ATTEMPT1_SOURCE',
                                             cls.candidate_path.with_name('chat-robustness-attempt1-source.json')))
        cls.candidate = pub.strict_json(cls.candidate_path.read_bytes())
        cls.source = pub.strict_json(cls.source_path.read_bytes())

    def mapping(self, start=920000001):
        return {old: start + index for index, old in enumerate(sorted(pub.OWNED))}

    def manifest(self, fake=True):
        return pub.prepare(self.candidate, self.source, self.mapping(), fake)

    def test_exact_receipt_and_forward_endpoints(self):
        mapping = self.mapping(777000001)
        parsed = pub.receipt(json.dumps({str(key): value for key, value in mapping.items()}))
        result = pub.prepare(self.candidate, self.source, parsed)
        self.assertEqual('offline-allocated-ids-unqualified', result['state'])
        expected = [dict(edge, sourceId=mapping.get(edge['sourceId'], edge['sourceId']),
                         targetId=mapping.get(edge['targetId'], edge['targetId']))
                    for edge in self.candidate['links']]
        self.assertEqual(expected, result['links'])
        all_ids = {row['id'] for row in result['memberWrites'] + result['borrowedMembers']}
        self.assertEqual({mapping[key] for key in pub.OWNED - {pub.ROOT}} | pub.BORROWED, all_ids)
        root = pub.strict_json(result['rootWritesLast'][0]['content'])
        self.assertEqual(mapping[153070], root['entry'])
        self.assertEqual(all_ids | {148925}, {row['id'] for row in root['members']})
        self.assertEqual({mapping[pub.ROOT]}, {row['id'] for row in result['rootWritesLast']})
        self.assertEqual(16, len(result['memberWrites']))
        self.assertEqual(27, len(result['links']))
        self.assertTrue(all(edge['sourceId'] in mapping.values() or edge['targetId'] in mapping.values()
                            for edge in result['links']))

    def test_receipt_raw_duplicates_aliases_missing_unknown(self):
        raw = json.dumps({str(key): value for key, value in self.mapping().items()})
        duplicate = raw[:-1] + ',"151125":999999999}'
        cases = [duplicate, raw.replace('"151125"', '"0151125"'),
                 raw.replace('"151125"', '"+151125"'),
                 raw.replace('"151125"', '"151125.0"'),
                 json.dumps({key: value for key, value in self.mapping().items() if key != 151125}),
                 raw[:-1] + ',"1":777}', '[]']
        for value in cases:
            with self.subTest(value=value[:35]), self.assertRaises(ValueError):
                pub.receipt(value)

    def test_boolean_int64_duplicate_and_reserved_id_rejections(self):
        for value in (True, False, 0, -1, 2**63, 1.0, '777', 151112, 148925,
                      153064, 900419320001, 153055, 152812, 152800, 149472, 920000002):
            mapping = self.mapping()
            mapping[151125] = value
            with self.subTest(value=value), self.assertRaises(ValueError):
                pub.prepare(self.candidate, self.source, mapping)
        mapping = self.mapping()
        mapping.pop(151125)
        mapping[True] = 777000001
        with self.assertRaises(ValueError):
            pub.prepare(self.candidate, self.source, mapping)
        mapping = self.mapping()
        mapping[151125] = 2**63 - 1
        pub.prepare(self.candidate, self.source, mapping)

    def test_source_candidate_body_hash_and_borrowed_drift_fail_closed(self):
        for subject in ('source', 'candidate', 'borrowed', 'hash', 'private', 'edge'):
            candidate, source = copy.deepcopy(self.candidate), copy.deepcopy(self.source)
            if subject == 'source':
                root = (source['roots'][0] if type(source['roots']) is list else source['roots'][str(pub.ROOT)])
                root['content'] += ' '
            elif subject == 'candidate':
                candidate['members']['153071']['content'] += ' '
            elif subject == 'borrowed':
                candidate['members']['151112']['name'] += ' changed'
            elif subject == 'hash':
                candidate['members']['153071']['sha256'] = '0' * 64
            elif subject == 'private':
                candidate['externalNodes'][0]['content'] = 'forbidden'
            else:
                candidate['links'][0]['context'] += ' '
            with self.subTest(subject=subject), self.assertRaises(ValueError):
                pub.prepare(candidate, source, self.mapping())

    def test_inverse_parity_native_refs_and_literal_preservation(self):
        mapping = self.mapping()
        inverse = {value: key for key, value in mapping.items()}
        candidate_before, source_before = pub.encoded(self.candidate), pub.encoded(self.source)
        result = self.manifest()
        for row in result['memberWrites']:
            original = self.candidate['members'][str(inverse[row['id']])]
            self.assertEqual({key: value for key, value in original.items()
                              if key not in {'id', 'content', 'sha256', 'bytes'}},
                             {key: value for key, value in row.items()
                              if key not in {'id', 'content', 'sha256', 'bytes'}})
            if row['type'] == 'process-step':
                self.assertEqual(pub.strict_json(original['content']),
                                 pub.strict_json(pub.remap_step(row['content'], inverse)))
            else:
                self.assertEqual(original['content'], row['content'])
        literal = '{"tool":151125,"tools":[151125],"context":[{"node":151125}],"input":{"literal":151125,"text":"151125"}}'
        actual = pub.strict_json(pub.remap_step(literal, mapping))
        self.assertEqual(mapping[151125], actual['tool'])
        self.assertEqual([mapping[151125]], actual['tools'])
        self.assertEqual(mapping[151125], actual['context'][0]['node'])
        self.assertEqual({'literal': 151125, 'text': '151125'}, actual['input'])
        before_root = pub.strict_json(self.candidate['roots'][str(pub.ROOT)]['content'])
        restored_root = pub.strict_json(result['rootWritesLast'][0]['content'])
        restored_root['entry'] = inverse[restored_root['entry']]
        if restored_root.get('exception'):
            restored_root['exception'] = inverse[restored_root['exception']]
        original_hashes = {item['id']: item['sha256'] for item in before_root['members']}
        for item in restored_root['members']:
            item['id'] = inverse.get(item['id'], item['id'])
            item['sha256'] = original_hashes[item['id']]
        restored_root['transitionsSha256'] = before_root['transitionsSha256']
        self.assertEqual(before_root, restored_root)
        self.assertEqual(candidate_before, pub.encoded(self.candidate))
        self.assertEqual(source_before, pub.encoded(self.source))

    def test_hashes_rootlast_envelope_and_original_provenance(self):
        result = self.manifest()
        envelope = result['backendEnvelope']
        rows = result['memberWrites'] + result['borrowedMembers'] + result['externalNodes']
        hashes = {row['id']: row['sha256'] for row in rows}
        for row in result['memberWrites'] + result['rootWritesLast']:
            self.assertEqual(pub.digest(row['content']), row['sha256'])
            self.assertEqual(len(row['content'].encode()), row['bytes'])
        root = pub.strict_json(result['rootWritesLast'][0]['content'])
        self.assertTrue(all(item['sha256'] == hashes[item['id']] for item in root['members']))
        expected_rows = sorted([edge['sourceId'], edge['targetId'], edge['context']]
                               for edge in result['links'])
        self.assertEqual(pub.digest(pub.encoded(expected_rows)), root['transitionsSha256'])
        self.assertEqual(result['rootWritesLast'][0], next(iter(envelope['roots'].values())))
        self.assertEqual(set(envelope['members']), {str(row['id']) for row in rows if 'content' in row})
        self.assertEqual(153064, envelope['artifact']['sourceRootId'])
        self.assertEqual(self.candidate['artifact']['sourceRootSha256'], envelope['artifact']['sourceRootSha256'])
        self.assertEqual(pub.source_view(self.source)['thoughtBaseline'], envelope['artifact']['unchangedThought'])
        self.assertEqual({'chat': 153064, 'thought': 153055, 'persona': 148925}, result['rollbackSelectors'])
        self.assertEqual(self.candidate['externalNodes'], result['externalNodes'])
        self.assertTrue(all('content' not in row for row in result['externalNodes']))
        self.assertEqual([self.candidate['members'][str(key)] for key in sorted(pub.BORROWED)],
                         result['borrowedMembers'])

    def test_payload_tamper_validator(self):
        baseline = self.manifest()
        pub.validate_manifest(self.candidate, self.source, baseline)
        for subject in ('body', 'root', 'edge', 'borrowed', 'metadata', 'projection', 'allocation'):
            value = copy.deepcopy(baseline)
            if subject == 'body':
                value['memberWrites'][0]['content'] += ' '
            elif subject == 'root':
                value['rootWritesLast'] = []
            elif subject == 'edge':
                value['links'][0]['targetId'] = 1
            elif subject == 'borrowed':
                value['borrowedMembers'][0]['sha256'] = '0' * 64
            elif subject == 'metadata':
                value['allocationMetadata']['access'] = 'None'
            elif subject == 'projection':
                value['backendEnvelope']['artifact']['sourceRootId'] = 1
            else:
                value['allocationMap']['151125'] = True
            with self.subTest(subject=subject), self.assertRaises(ValueError):
                pub.validate_manifest(self.candidate, self.source, value)

    def test_cli_fake_actual_exclusive_and_protection(self):
        script = str(Path(pub.__file__).resolve())
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            receipt = directory / 'receipt.json'
            receipt.write_text(json.dumps({str(key): value for key, value in self.mapping(778000001).items()}))
            common = [sys.executable, '-B', script, '--candidate', str(self.candidate_path),
                      '--source', str(self.source_path)]
            for mode in (['--fake-ids'], ['--allocation-map', str(receipt)]):
                output = directory / ('fake.json' if mode[0] == '--fake-ids' else 'actual.json')
                run = subprocess.run(common + mode + ['--output', str(output)], capture_output=True, text=True)
                self.assertEqual(0, run.returncode, run.stderr)
                self.assertEqual(17, json.loads(run.stdout)['ownedNodes'])
                self.assertEqual(0o600, stat.S_IMODE(output.stat().st_mode))
                before = output.read_bytes()
                repeat = subprocess.run(common + mode + ['--output', str(output)], capture_output=True)
                self.assertNotEqual(0, repeat.returncode)
                self.assertEqual(before, output.read_bytes())
                pub.validate_manifest(self.candidate, self.source, pub.strict_json(before))

    def test_cli_bad_input_never_creates_output(self):
        script = str(Path(pub.__file__).resolve())
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            for case in ('candidate', 'source', 'duplicate', 'alias', 'raw-newlines'):
                candidate, source = self.candidate_path, self.source_path
                output = directory / (case + '-output.json')
                mode = ['--fake-ids']
                if case in {'candidate', 'raw-newlines'}:
                    candidate = directory / (case + '.json')
                    raw = self.candidate_path.read_bytes()
                    candidate.write_bytes(raw + b' ' if case == 'candidate' else raw.replace(b'\n', b'\r\n'))
                elif case == 'source':
                    source = directory / 'source.json'
                    source.write_bytes(self.source_path.read_bytes() + b' ')
                else:
                    receipt = directory / (case + '.json')
                    raw = json.dumps({str(key): value for key, value in self.mapping().items()})
                    receipt.write_text(raw[:-1] + ',"151125":777}' if case == 'duplicate'
                                       else raw.replace('"151125"', '"0151125"'))
                    mode = ['--allocation-map', str(receipt)]
                run = subprocess.run([sys.executable, '-B', script, '--candidate', str(candidate),
                                      '--source', str(source), *mode, '--output', str(output)],
                                     capture_output=True)
                with self.subTest(case=case):
                    self.assertNotEqual(0, run.returncode)
                    self.assertFalse(output.exists())


class Attempt2PublicationTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.candidate_path = pub.DEFAULT_CANDIDATE.with_name('chat-robustness-attempt2-candidate.json')
        cls.source_path = cls.candidate_path.with_name('chat-robustness-attempt2-source.json')
        cls.candidate = pub.strict_json(cls.candidate_path.read_bytes())
        cls.source = pub.strict_json(cls.source_path.read_bytes())
        cls.owned = set(cls.candidate['artifact']['ownedNodeIds'])
        cls.borrowed = set(cls.candidate['artifact']['borrowedMemberIds'])
        cls.root = 900421090002

    def mapping(self, start=920000001):
        return {key: start + index for index, key in enumerate(sorted(self.owned))}

    def test_exact_fifteen_forward_refs_hashes_rootlast_and_provenance(self):
        mapping = self.mapping(779000001)
        result = pub.prepare(self.candidate, self.source, mapping)
        pub.validate_manifest(self.candidate, self.source, result)
        self.assertEqual(14, len(result['memberWrites']))
        self.assertEqual(8, len(result['borrowedMembers']))
        self.assertEqual(27, len(result['links']))
        self.assertEqual([mapping[self.root]], [row['id'] for row in result['rootWritesLast']])
        self.assertEqual([dict(edge, sourceId=mapping.get(edge['sourceId'], edge['sourceId']),
                               targetId=mapping.get(edge['targetId'], edge['targetId']))
                          for edge in self.candidate['links']], result['links'])
        rows = result['memberWrites'] + result['borrowedMembers']
        hashes = {row['id']: row['sha256'] for row in rows}
        hashes[148925] = self.candidate['externalNodes'][0]['declaredMemberSha256']
        root = pub.strict_json(result['rootWritesLast'][0]['content'])
        self.assertEqual(23, len(root['members']))
        self.assertEqual(hashes, {row['id']: row['sha256'] for row in root['members']})
        self.assertEqual(pub.transition_hash(result['links']), root['transitionsSha256'])
        for row in result['memberWrites'] + result['rootWritesLast']:
            self.assertEqual(pub.digest(row['content']), row['sha256'])
            self.assertEqual(len(row['content'].encode()), row['bytes'])
        envelope = result['backendEnvelope']
        self.assertEqual({key: mapping[value] for key, value in
                          self.candidate['artifact']['sourceToCandidateIds'].items()},
                         envelope['artifact']['sourceToCandidateIds'])
        self.assertEqual(153229, envelope['artifact']['sourceRootId'])
        self.assertEqual({'chat': 153229, 'thought': 153055, 'persona': 148925}, result['rollbackSelectors'])
        self.assertEqual([153229, 153064, 152812, 152800], result['retainedRollbackRoots'])
        self.assertEqual(pub.ATTEMPT2_CANDIDATE_SHA256, result['candidateSha256'])
        self.assertEqual(pub.ATTEMPT2_SOURCE_SHA256, result['sourceSnapshotSha256'])
        self.assertEqual([self.candidate['members'][str(key)] for key in sorted(self.borrowed)],
                         result['borrowedMembers'])

    def test_inverse_semantics_and_declared_private_metadata(self):
        before = pub.encoded(self.candidate), pub.encoded(self.source)
        mapping = self.mapping()
        inverse = {value: key for key, value in mapping.items()}
        result = pub.prepare(self.candidate, self.source, mapping, True)
        for row in result['memberWrites']:
            original = self.candidate['members'][str(inverse[row['id']])]
            if row['type'] == 'process-step':
                self.assertEqual(pub.strict_json(original['content']),
                                 pub.strict_json(pub.remap_step(row['content'], inverse)))
            else:
                self.assertEqual(original['content'], row['content'])
        self.assertEqual(self.candidate['externalNodes'], result['externalNodes'])
        external_pins = [row for row in result['sourcePins'] if row['id'] in pub.EXTERNAL]
        self.assertEqual(3, len(external_pins))
        for row in external_pins:
            self.assertFalse(row['freshBodyHashVerified'])
            self.assertFalse({'content', 'sha256', 'bytes'} & set(row))
        self.assertEqual(self.candidate['externalNodes'][0]['declaredMemberSha256'],
                         external_pins[0]['declaredMemberSha256'])
        self.assertEqual(before, (pub.encoded(self.candidate), pub.encoded(self.source)))

    def test_fifteen_receipt_refusals_and_reserved_source_ids(self):
        mapping = self.mapping()
        raw = json.dumps({str(key): value for key, value in mapping.items()})
        first = str(min(self.owned))
        for bad in (raw[:-1] + ',"' + first + '":999}',
                    raw.replace('"' + first + '"', '"0' + first + '"'),
                    raw.replace('"' + first + '"', '"+' + first + '"'),
                    raw.replace('"' + first + '"', '"' + first + '.0"'),
                    json.dumps({str(key): value for key, value in mapping.items() if key != int(first)}),
                    raw[:-1] + ',"1":777}', '[]',
                    json.dumps({str(key): value for key, value in PublicationTests.mapping(self).items()})):
            with self.subTest(receipt=bad[:25]), self.assertRaises(ValueError):
                pub.receipt(bad, self.owned)
        source_ids = set(map(int, self.source['members'])) | {153229}
        for value in [True, False, 0, -1, 2**63, 1.0, '777', mapping[max(self.owned)],
                      *sorted(source_ids | self.owned | pub.EXTERNAL | {153064, 153055, 152812, 152800})]:
            bad = dict(mapping)
            bad[min(self.owned)] = value
            with self.subTest(collision=value), self.assertRaises(ValueError):
                pub.prepare(self.candidate, self.source, bad)
        bad = dict(mapping)
        del bad[min(self.owned)]
        bad[True] = 777000001
        with self.assertRaises(ValueError):
            pub.prepare(self.candidate, self.source, bad)
        bad = dict(mapping)
        bad[min(self.owned)] = 2**63 - 1
        pub.prepare(self.candidate, self.source, bad)

    def test_retained_family_raw_receipts_rejected_before_output(self):
        previous = pub.strict_json(pub.DEFAULT_CANDIDATE.with_name('chat-robustness-attempt1-source.json').read_bytes())
        previous_view = pub.source_view(previous)
        current_view = pub.source_view(self.source)
        retained = {row['id'] for row in previous_view['members'] + previous_view['roots']}
        retained |= {row['id'] for row in previous_view['thoughtBaseline']['memberPins']}
        retained |= {row['id'] for row in current_view['members'] + current_view['roots']}
        retained |= pub.EXTERNAL | {153055, 152812, 152800}
        missing_before_fix = {149471, 149472, 152801, 152802, 152809, *range(153056, 153064),
                              151125, *range(153065, 153075)}
        self.assertEqual(24, len(missing_before_fix))
        self.assertTrue(missing_before_fix <= retained)
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            receipt = directory / 'receipt.json'
            for attempt, candidate_path, owned in ((1, pub.DEFAULT_CANDIDATE, pub.OWNED),
                                                     (2, self.candidate_path, self.owned)):
                for collision in sorted(retained):
                    values = {key: 930000001 + index for index, key in enumerate(sorted(owned))}
                    values[min(owned)] = collision
                    receipt.write_text(json.dumps({str(key): value for key, value in values.items()}))
                    output = directory / f'rejected-{attempt}-{collision}.json'
                    run = subprocess.run([sys.executable, '-B', pub.__file__, '--candidate', str(candidate_path),
                                          '--allocation-map', str(receipt), '--output', str(output)], capture_output=True)
                    with self.subTest(family=attempt, retained=collision):
                        self.assertNotEqual(0, run.returncode)
                        self.assertFalse(output.exists())

    def test_retention_resources_missing_or_changed_fail_before_output(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            resources = directory / 'resources'
            resources.mkdir()
            for attempt in (1, 2):
                name = f'chat-robustness-attempt{attempt}-source.json'
                (resources / name).write_bytes((pub.DEFAULT_CANDIDATE.parent / name).read_bytes())
            for attempt in (1, 2):
                resource = resources / f'chat-robustness-attempt{attempt}-source.json'
                original = resource.read_bytes()
                for failure in ('missing', 'changed'):
                    if failure == 'missing':
                        resource.unlink()
                    else:
                        resource.write_bytes(original + b' ')
                    output = directory / f'{attempt}-{failure}.json'
                    run = subprocess.run([sys.executable, '-B', pub.__file__, '--candidate', str(self.candidate_path),
                                          '--fake-ids', '--retention-directory', str(resources),
                                          '--output', str(output)], capture_output=True)
                    with self.subTest(resource=attempt, failure=failure):
                        self.assertNotEqual(0, run.returncode)
                        self.assertFalse(output.exists())
                    resource.write_bytes(original)
            output = directory / 'valid-resources.json'
            run = subprocess.run([sys.executable, '-B', pub.__file__, '--candidate', str(self.candidate_path),
                                  '--fake-ids', '--retention-directory', str(resources), '--output', str(output)],
                                 capture_output=True, text=True)
            self.assertEqual(0, run.returncode, run.stderr)
            self.assertEqual('04afcb5b68c46f3bdd1af3ea9b024848c567505e776cb5da912b532e8b4f44d0',
                             pub.digest(output.read_text()))

    def test_valid_nonlinear_int64_receipt_still_remaps_exactly(self):
        values = {key: 880000001 + index * index * 17 for index, key in enumerate(sorted(self.owned))}
        values[max(self.owned)] = 2**63 - 1
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            receipt = directory / 'receipt.json'
            receipt.write_text(json.dumps({str(key): value for key, value in reversed(list(values.items()))}))
            output = directory / 'nonlinear.json'
            run = subprocess.run([sys.executable, '-B', pub.__file__, '--candidate', str(self.candidate_path),
                                  '--allocation-map', str(receipt), '--output', str(output)],
                                 capture_output=True, text=True)
            self.assertEqual(0, run.returncode, run.stderr)
            actual = pub.strict_json(output.read_bytes())
            self.assertEqual(values, {int(key): value for key, value in actual['allocationMap'].items()})
            self.assertEqual(pub.prepare(self.candidate, self.source, values), actual)
            pub.validate_manifest(self.candidate, self.source, actual)

    def test_family_and_payload_tamper_refusals(self):
        old_candidate = pub.strict_json(pub.DEFAULT_CANDIDATE.read_bytes())
        old_source = pub.strict_json(pub.DEFAULT_CANDIDATE.with_name('chat-robustness-attempt1-source.json').read_bytes())
        for candidate, source, mapping in ((self.candidate, old_source, self.mapping()),
                                            (old_candidate, self.source, PublicationTests.mapping(self))):
            with self.subTest(family=pub.family(candidate)), self.assertRaises(ValueError):
                pub.prepare(candidate, source, mapping)
        bad = copy.deepcopy(self.candidate)
        bad['members']['900421090001']['content'] = self.source['members']['152813']['content']
        with self.assertRaises(ValueError):
            pub.prepare(bad, self.source, self.mapping())
        baseline = pub.prepare(self.candidate, self.source, self.mapping(), True)
        for field in ('allocation', 'edge', 'body', 'root', 'private', 'mapping', 'protection'):
            bad = copy.deepcopy(baseline)
            if field == 'allocation':
                bad['allocationMap'][str(min(self.owned))] = True
            elif field == 'edge':
                bad['links'][0]['targetId'] = 1
            elif field == 'body':
                bad['memberWrites'][0]['content'] += ' '
            elif field == 'root':
                bad['rootWritesLast'] = []
            elif field == 'private':
                bad['externalNodes'][0]['sha256'] = '0' * 64
            elif field == 'mapping':
                bad['backendEnvelope']['artifact']['sourceToCandidateIds']['152813'] = 1
            else:
                bad['allocationMetadata']['access'] = 'None'
            with self.subTest(field=field), self.assertRaises(ValueError):
                pub.validate_manifest(self.candidate, self.source, bad)

    def test_cli_families_exact_output_allocation_exclusivity_and_protection(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            receipt = directory / 'receipt.json'
            receipt.write_text(json.dumps({str(key): value for key, value in self.mapping(780000001).items()}))
            common = [sys.executable, '-B', pub.__file__, '--candidate', str(self.candidate_path)]
            for mode in (['--fake-ids'], ['--allocation-map', str(receipt)]):
                output = directory / ('fake.json' if mode[0] == '--fake-ids' else 'allocated.json')
                run = subprocess.run(common + mode + ['--output', str(output)], capture_output=True, text=True)
                self.assertEqual(0, run.returncode, run.stderr)
                self.assertEqual(15, json.loads(run.stdout)['ownedNodes'])
                self.assertEqual(0o600, stat.S_IMODE(output.stat().st_mode))
                before = output.read_bytes()
                pub.validate_manifest(self.candidate, self.source, pub.strict_json(before))
                if mode[0] == '--fake-ids':
                    self.assertEqual('04afcb5b68c46f3bdd1af3ea9b024848c567505e776cb5da912b532e8b4f44d0',
                                     pub.digest(before.decode()))
                repeat = subprocess.run(common + mode + ['--output', str(output)], capture_output=True)
                self.assertNotEqual(0, repeat.returncode)
                self.assertEqual(before, output.read_bytes())
            target = directory / 'target'
            target.write_bytes(b'preserve')
            output = directory / 'symlink'
            output.symlink_to(target)
            run = subprocess.run(common + ['--fake-ids', '--output', str(output)], capture_output=True)
            self.assertNotEqual(0, run.returncode)
            self.assertEqual(b'preserve', target.read_bytes())
            output = directory / 'wrong-family.json'
            run = subprocess.run(common + ['--source', str(pub.DEFAULT_CANDIDATE.with_name('chat-robustness-attempt1-source.json')),
                                            '--fake-ids', '--output', str(output)], capture_output=True)
            self.assertNotEqual(0, run.returncode)
            self.assertFalse(output.exists())
            output = directory / 'attempt1.json'
            run = subprocess.run([sys.executable, '-B', pub.__file__, '--fake-ids', '--output', str(output)],
                                 capture_output=True, text=True)
            self.assertEqual(0, run.returncode, run.stderr)
            self.assertEqual('0dc982a6a65a772063a496493cbb0a981a0612c625e5ed977948610b387c1047',
                             pub.digest(output.read_text()))


class DirectPublicationTests(unittest.TestCase):
    candidate_name = 'chat-direct-reply-candidate.json'
    rollback_chat = 153229

    @classmethod
    def setUpClass(cls):
        cls.path = pub.DEFAULT_CANDIDATE.with_name(cls.candidate_name)
        cls.candidate = pub.strict_json(cls.path.read_bytes())
        cls.source = pub.strict_json(cls.path.with_name('chat-direct-reply-source.json').read_bytes())
        cls.owned = set(cls.candidate['artifact']['ownedNodeIds'])

    def mapping(self):
        return {key: 940000001 + index * 17 for index, key in enumerate(sorted(self.owned))}

    def test_direct_native_remap_and_preservation(self):
        mapping = self.mapping()
        original = pub.encoded(self.candidate), pub.encoded(self.source)
        result = pub.prepare(self.candidate, self.source, mapping, True)
        pub.validate_manifest(self.candidate, self.source, result)
        self.assertEqual((4, 1, 4), (len(result['memberWrites']), len(result['borrowedMembers']), len(result['links'])))
        self.assertEqual([self.candidate['members']['151112']], result['borrowedMembers'])
        self.assertEqual(self.candidate['externalNodes'], result['externalNodes'])
        self.assertTrue(all('content' not in row for row in result['externalNodes']))
        root = pub.strict_json(result['rootWritesLast'][0]['content'])
        self.assertEqual(1, root['maxJudgements'])
        self.assertEqual(6, len(root['members']))
        self.assertEqual(mapping[900551500002], root['entry'])
        self.assertEqual(pub.transition_hash(result['links']), root['transitionsSha256'])
        self.assertEqual([(151112, mapping[900551500002]),
                          (mapping[900551500005], mapping[900551500003]),
                          (mapping[900551500002], mapping[900551500003]),
                          (mapping[900551500003], mapping[900551500004])],
                         [(edge['sourceId'], edge['targetId']) for edge in result['links']])
        self.assertEqual([edge['context'] for edge in self.candidate['links']],
                         [edge['context'] for edge in result['links']])
        hashes = {row['id']: row['sha256'] for row in result['memberWrites'] + result['borrowedMembers']}
        hashes[148925] = self.candidate['externalNodes'][0]['declaredMemberSha256']
        self.assertEqual(hashes, {row['id']: row['sha256'] for row in root['members']})
        compose = pub.strict_json(result['backendEnvelope']['members'][str(mapping[900551500003])]['content'])
        self.assertEqual('qwen4:35b-a3b-q4_K_M', compose['model'])
        self.assertIs(False, compose['thinking'])
        self.assertFalse({'tools', 'noAnswerRetry'} & set(compose))
        inverse = {value: key for key, value in mapping.items()}
        for row in result['memberWrites']:
            before = self.candidate['members'][str(inverse[row['id']])]
            if row['type'] == 'process-step':
                self.assertEqual(pub.strict_json(before['content']),
                                 pub.strict_json(pub.remap_step(row['content'], inverse)))
            else:
                self.assertEqual(before['content'], row['content'])
        self.assertEqual({key: mapping[value] for key, value in self.candidate['artifact']['sourceToCandidateIds'].items()},
                         result['backendEnvelope']['artifact']['sourceToCandidateIds'])
        self.assertEqual({'chat': self.rollback_chat, 'thought': 153055, 'persona': 148925}, result['rollbackSelectors'])
        self.assertEqual(original, (pub.encoded(self.candidate), pub.encoded(self.source)))
        for field in ('mapping', 'private', 'protection', 'root', 'edge'):
            bad = copy.deepcopy(result)
            if field == 'mapping':
                bad['backendEnvelope']['artifact']['sourceToCandidateIds']['153229'] = 1
            elif field == 'private':
                bad['externalNodes'][0]['bodyRead'] = True
            elif field == 'protection':
                bad['allocationMetadata']['access'] = 'None'
            elif field == 'root':
                bad['rootWritesLast'] = []
            else:
                bad['links'][0]['context'] += ' '
            with self.subTest(field=field), self.assertRaises(ValueError):
                pub.validate_manifest(self.candidate, self.source, bad)

    def test_direct_receipts_and_all_retained_targets_fail_before_output(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            receipt = directory / 'receipt.json'
            output = directory / 'output.json'
            mapping = self.mapping()
            raw = json.dumps({str(key): value for key, value in mapping.items()})
            key = str(min(self.owned))
            bad_receipts = [raw[:-1] + ',"' + key + '":999}', raw.replace('"' + key + '"', '"0' + key + '"'),
                            raw.replace('"' + key + '"', '"+' + key + '"'),
                            raw[:-1] + ',"1":777}', '{}', '[]']
            for collision in sorted(pub.DIRECT_RETAINED_IDS | self.owned | pub.retained_ids(pub.DEFAULT_CANDIDATE.parent)):
                bad = dict(mapping)
                bad[min(self.owned)] = collision
                bad_receipts.append(json.dumps({str(key): value for key, value in bad.items()}))
            for value in (True, 0, -1, 2**63, 1.0, '777', mapping[max(self.owned)]):
                bad = dict(mapping)
                bad[min(self.owned)] = value
                bad_receipts.append(json.dumps({str(key): value for key, value in bad.items()}))
            for raw in bad_receipts:
                receipt.write_text(raw)
                run = subprocess.run([sys.executable, '-B', pub.__file__, '--candidate', str(self.path),
                                      '--allocation-map', str(receipt), '--output', str(output)], capture_output=True)
                self.assertNotEqual(0, run.returncode)
                self.assertFalse(output.exists())

    def test_direct_private_flags_mapping_and_policy_drift_refused_before_output(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            for field in ('private', 'mapping', 'owner', 'model', 'thinking'):
                candidate = copy.deepcopy(self.candidate)
                if field == 'private':
                    candidate['externalNodes'][0]['bodyRead'] = True
                elif field == 'mapping':
                    candidate['artifact']['sourceToCandidateIds']['153229'] = 1
                elif field == 'owner':
                    candidate['roots']['900551500001']['access'] = 'None'
                else:
                    row = candidate['members']['900551500003']
                    step = pub.strict_json(row['content'])
                    step[field] = 'different' if field == 'model' else True
                    row['content'] = pub.encoded(step)
                    row.update(sha256=pub.digest(row['content']), bytes=len(row['content'].encode()))
                path = directory / (field + '.json')
                path.write_text(pub.encoded(candidate))
                output = directory / (field + '-output.json')
                run = subprocess.run([sys.executable, '-B', pub.__file__, '--candidate', str(path),
                                      '--source', str(self.path.with_name('chat-direct-reply-source.json')),
                                      '--fake-ids', '--output', str(output)], capture_output=True)
                with self.subTest(field=field):
                    self.assertNotEqual(0, run.returncode)
                    self.assertFalse(output.exists())

    def test_direct_cli_fake_and_exact_raw_pins(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            output = directory / 'fake.json'
            common = [sys.executable, '-B', pub.__file__, '--candidate', str(self.path), '--fake-ids']
            run = subprocess.run(common + ['--output', str(output)], capture_output=True, text=True)
            self.assertEqual(0, run.returncode, run.stderr)
            self.assertEqual((5, 6, 4), tuple(json.loads(run.stdout)[key] for key in ('ownedNodes', 'members', 'edges')))
            self.assertEqual(0o600, stat.S_IMODE(output.stat().st_mode))
            pub.validate_manifest(self.candidate, self.source, pub.strict_json(output.read_bytes()))
            for name in ('candidate', 'source'):
                changed = directory / (name + '.json')
                path = self.path if name == 'candidate' else self.path.with_name('chat-direct-reply-source.json')
                changed.write_bytes(path.read_bytes() + b' ')
                target = directory / (name + '-refused.json')
                run = subprocess.run(common + ['--' + name, str(changed), '--output', str(target)], capture_output=True)
                self.assertNotEqual(0, run.returncode)
                self.assertFalse(target.exists())


class TranscriptPublicationTests(DirectPublicationTests):
    candidate_name = 'chat-transcript-candidate.json'
    rollback_chat = 153587

    def test_transcript_family_and_selected_workflow_ids_are_reserved(self):
        self.assertEqual(4, pub.family(self.candidate))
        self.assertEqual(3, pub.family(pub.strict_json(self.path.with_name('chat-direct-reply-candidate.json').read_bytes())))
        for selected in (153587, 153588, 153589, 153590, 153591):
            mapping = self.mapping()
            mapping[min(self.owned)] = selected
            with self.subTest(selected=selected), self.assertRaisesRegex(ValueError, 'collide'):
                pub.prepare(self.candidate, self.source, mapping)
        mapping = self.mapping()
        mapping[min(self.owned)] = 153592
        pub.prepare(self.candidate, self.source, mapping)
        result = pub.prepare(self.candidate, self.source, self.mapping(), True)
        self.assertEqual([153587, 153229, 152812, 152800], result['retainedRollbackRoots'])
        self.assertEqual(pub.TRANSCRIPT_CANDIDATE_SHA256, result['candidateSha256'])
        self.assertEqual('0cb9aef9b44541abe4fb323800b3eeaa237e5e37036b46b117d3d9baa8b623f1', result['sourceSnapshotSha256'])


if __name__ == '__main__':
    parser = argparse.ArgumentParser(add_help=False)
    parser.add_argument('--candidate')
    parser.add_argument('--source')
    args, remaining = parser.parse_known_args()
    if args.candidate:
        os.environ['ATTEMPT1_CANDIDATE'] = args.candidate
    if args.source:
        os.environ['ATTEMPT1_SOURCE'] = args.source
    unittest.main(argv=[sys.argv[0]] + remaining)
