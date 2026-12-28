"""Prepare the thought process without own replies offline; never allocate, publish or call a model.

Use --fake-ids for native qualification or --allocation-map for an exact Ops receipt.
Output is a preparation manifest that still needs native Load, the step-code probe and QA.
"""

from pathlib import Path

from thought_publication import ThoughtPublication


SOURCE_ROOT = 157873
BORROWED = frozenset({149471})
WORKFLOWS = Path(__file__).resolve().parents[2] / "ai-core/workflows"
DEFAULT_CANDIDATE = WORKFLOWS / "gangolf-thoughts-clean-candidate.json"
DEFAULT_SOURCE = WORKFLOWS / "gangolf-thoughts-clean-source.json"
PUBLICATION = ThoughtPublication(
    description=__doc__,
    source_sha256="03d1ce9e7daee6e9e4c04f0662d4c67b1c4f3fde778be99bf577612b28340c8d",
    candidate_sha256="fa8acb61546f1322b4670cee11720b2e4d9ef8b21db0c18653e43d53c02693c3",
    source_root=SOURCE_ROOT,
    borrowed=BORROWED,
    rollback_selectors={"thought": SOURCE_ROOT, "aiCoreRevision": "39e89f77a8caf08669c23921245e43250f1c102c"},
    source_path=DEFAULT_SOURCE,
    candidate_path=DEFAULT_CANDIDATE,
)


if __name__ == "__main__":
    PUBLICATION.main()
