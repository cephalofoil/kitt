<!--
The test card. Fill in every (...), leave out the notes in this comment.

- in the ticket's language, the headings too, in plain words: no file names, no function names
- for the person who tests the change and has not read the code; read in a minute, at most 2500 characters
- three to five steps at most, each with what is to be seen
- say what was not checked; a card that hides it is worth nothing. When the project's stack did not start or signing in failed, "Not checked" names what nobody looked at because of it, and the reason in plain words
- one to three pictures, each large and cut to what changed; none taller than 2.6 times its width
- with a red check, or one that did not run, the first line is **Not ready: (which check, and why)** instead
- "Tests or checks changed" is left out when the run changed no existing test, no check in kitt.toml and no CI; when it did, it always stands there
- "Please decide" is left out when there is nothing to decide
-->
**Ready to test: (what changed for the person using the app, in one line)**

**What is new?** (two to four sentences: how it was, how it is now, what stays as it was)

![(what it shows)](...)

**How to test it:**
1. (do this: this is what you see)
2. (the edge case worth trying: this is what you see)

**Checked:** (which tests cover what, and whether CI is green)
**Not checked:** (what nobody has looked at yet, such as the look on an iPhone)
**Tests or checks changed:** (which existing test or check rule is different now, what it demanded before and demands now, and why the ticket needs that)
**Please decide:** (a choice you made that the person may want otherwise)

---
kitt test card · `(branch)` · [PR #(number)]((link)) · commit (first seven characters)
