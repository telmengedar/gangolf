"""Execute the published gate member against synthetic candidates, one case per rule."""

import json
import unittest

import prepare_thought_gate_publication as tool


class Context(dict):
    """Mirror the dict-with-attributes object the step runner hands to each phase."""

    def __getattr__(self, key):
        return self[key]

    def __setattr__(self, key, value):
        self[key] = value


def phase(name, argument):
    """Run one phase in a fresh namespace, as the runner executes the member source."""
    source = next(row["content"] for row in json.loads(tool.DEFAULT_CANDIDATE.read_text())["members"].values()
                  if row["type"] == "process-step-code")
    namespace = {"__name__": "__workflow__"}
    exec(compile(source, "<workflow>", "exec"), namespace)
    return namespace[name](argument)


def gate(candidate):
    """Return the execute result, the traversal edge and the exported candidate."""
    context = Context(candidate=candidate)
    result = phase("execute", context)
    return result, phase("traversal", Context(context, result=result["value"])), context.candidate


class ThoughtGateTests(unittest.TestCase):
    """Pin each predicate rule and the single permitted normalization."""

    def assertRoute(self, candidate, edge, kept=None):
        """Assert the named edge and, when given, the exact exported candidate."""
        result, actual, exported = gate(candidate)
        self.assertEqual(result, {"mode": "result", "value": None})
        self.assertEqual(actual, edge, candidate[:80])
        if kept is not None:
            self.assertEqual(exported, kept)

    def test_clean_single_paragraphs_pass_unchanged(self):
        """Emphasis, lowercase protocol words, near-miss headings and word fragments are not malformed."""
        for text in ["Plain synthetic thought about a friendly habit.",
                     "*An italic-wrapped synthetic thought.*",
                     "*Title* followed by one synthetic sentence.",
                     "Two sentences. They share one paragraph.",
                     "A skip, an insight and a report in lowercase prose.",
                     "A note about user json.",
                     "Lowercase assistantreply and existingthoughts are not the protocol fields.",
                     "SKIP_ME, INSIGHT_2 and REPORT2 are identifiers, not the words.",
                     "Skip and Report with a capital letter only.",
                     "SKIPPED and REPORTING and INSIGHTFUL are fragments.",
                     "A synthetic thought\n#1 reads as a hashtag",
                     "A synthetic thought\n    # four spaces is not a heading",
                     "####### seven marks is not a heading",
                     "A synthetic thought with an assistant reply mentioned in words.",
                     "é" * 512]:
            with self.subTest(text=text[:40]):
                self.assertRoute(text, "pass", text)

    def test_surrounding_whitespace_is_trimmed_and_passes(self):
        """The exported candidate is the trimmed text."""
        self.assertRoute(" \n  Synthetic thought.  \n\n", "pass", "Synthetic thought.")

    def test_rejected_forms_name_the_reject_edge(self):
        """Empty, multi-paragraph, heading, protocol and oversize candidates are all rejected."""
        for label, text in [("empty", ""), ("blank", "  \n \n"),
                            ("paragraphs", "First paragraph.\n\nSecond paragraph."),
                            ("whitespace-only separator", "First paragraph.\n \nSecond paragraph."),
                            ("inner heading", "A synthetic thought\n## Notes"),
                            ("three space heading", "A synthetic thought\n   # three spaces"),
                            ("six marks", "A synthetic thought\n###### six"),
                            ("bare mark", "A synthetic thought\n#"),
                            ("assistantReply", "A thought naming assistantReply here."),
                            ("existingThoughts", "A thought naming existingThoughts here."),
                            ("user JSON", "A thought naming user JSON here."),
                            ("SKIP", "A thought that says SKIP inside."),
                            ("INSIGHT", "A thought that says INSIGHT inside."),
                            ("REPORT", "A thought that says REPORT inside."),
                            ("UNSUPPORTED", "A thought that says UNSUPPORTED inside."),
                            ("punctuated word", "(REPORT) is shouted in brackets."),
                            ("one byte over", "a" * 1025),
                            ("multibyte over", "é" * 513)]:
            with self.subTest(label=label):
                self.assertRoute(text, "reject")

    def test_byte_limit_is_inclusive(self):
        """Exactly 1024 bytes passes, so only the 1025th byte is rejected."""
        self.assertRoute("a" * 1024, "pass", "a" * 1024)
        self.assertRoute("a" * 1025, "reject")

    def test_scaffold_line_is_removed_once_with_its_blank_line(self):
        """A heading or short label above one blank line is stripped and the rest passes."""
        for text in ["# Thought\n\nSynthetic body.", "## Thought\n\nSynthetic body.",
                     "**Form a thought:**\n\nSynthetic body.", "Thought:\n\nSynthetic body.",
                     "_Thought:_\n\nSynthetic body.", "  \n# Thought\n\nSynthetic body.\n",
                     "# Thought\n \nSynthetic body.", "# Thought\n\n\nSynthetic body."]:
            with self.subTest(text=text):
                self.assertRoute(text, "pass", "Synthetic body.")

    def test_scaffold_size_limits_are_inclusive(self):
        """A 60 character heading and a 40 character label strip, one more character does not."""
        for scaffold, edge in [("# " + "h" * 58, "pass"), ("# " + "h" * 59, "reject"),
                               ("l" * 39 + ":", "pass"), ("l" * 40 + ":", "reject")]:
            with self.subTest(scaffold=len(scaffold)):
                self.assertRoute(scaffold + "\n\nSynthetic body.", edge)

    def test_non_scaffold_first_lines_are_not_stripped(self):
        """Sentences, inner colons and a missing blank line keep the whole candidate rejected."""
        for label, text in [("sentence", "**One useful sentence here.**\n\nSynthetic body."),
                            ("question", "Is this a thought?:\n\nSynthetic body."),
                            ("inner colon", "Note: label:\n\nSynthetic body."),
                            ("bare colon", ":\n\nSynthetic body."),
                            ("no blank line", "# Thought\nSynthetic body."),
                            ("no blank line, two body lines", "# Thought\nline two\nline three"),
                            ("internal period", "Version 2.0:\n\nSynthetic body."),
                            ("internal exclamation", "A great thought!:\n\nSynthetic body."),
                            ("no colon", "Thought\n\nSynthetic body.")]:
            with self.subTest(label=label):
                self.assertRoute(text, "reject")

    def test_scaffold_is_removed_only_once(self):
        """A second scaffold or a further paragraph after the first strip is still rejected."""
        self.assertRoute("# First\n\n# Second\n\nSynthetic body.", "reject")
        self.assertRoute("# Thinking Process:\n\nStep one.\n\nStep two.", "reject")

    def test_scaffold_remainder_naming_a_protocol_token_is_rejected(self):
        """A stripped remainder that still names a protocol token is rejected."""
        self.assertRoute("# Thought\n\nA body naming existingThoughts.", "reject")


if __name__ == "__main__":
    unittest.main()
