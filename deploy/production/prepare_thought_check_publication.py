"""Prepare the thought process whose check reads no earlier thought offline; never allocate, publish or call a model.

Use --fake-ids for native qualification or --allocation-map for an exact Ops receipt.
Output is a preparation manifest that still needs native Load, the step-code probe and QA.
"""

from pathlib import Path

from thought_publication import ThoughtPublication


SOURCE_ROOT = 160799
BORROWED = frozenset({149471, 160815})
WORKFLOWS = Path(__file__).resolve().parents[2] / "ai-core/workflows"
DEFAULT_CANDIDATE = WORKFLOWS / "gangolf-thoughts-check-candidate.json"
DEFAULT_SOURCE = WORKFLOWS / "gangolf-thoughts-check-source.json"
PUBLICATION = ThoughtPublication(
    description=__doc__,
    source_sha256="0349f9ee2b138bf8fbb669ab6a9b4116a002377e4fe22d9891bc1ff5a44b4309",
    candidate_sha256="94b9958d3052f7540a9d9778f80e512fc7a71287b57df589b5b8eb5d82eba8d3",
    source_root=SOURCE_ROOT,
    borrowed=BORROWED,
    rollback_selectors={"thought": SOURCE_ROOT},
    source_path=DEFAULT_SOURCE,
    candidate_path=DEFAULT_CANDIDATE,
)


if __name__ == "__main__":
    PUBLICATION.main()
