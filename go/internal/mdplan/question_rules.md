- **Body.** The whole question, for a reader who can't see the conversation, in the format below, not
  squeezed into one line. No secrets or private data, since the plan is stored in gad and shown on its page. No headings, and no line
  that starts with a bold label (`**Options:**`): write the labels plain, as below. gad refuses a heading or a
  `**Relevant files**:` line in a body, since the entry's text would end there.

  ```markdown
  <Background, in a few sentences. Name every task and term in full.>

  - A: <option>. <What it means.> Cost: <what it costs or risks>
  - B: <option>. <What it means.> Cost: <what it costs or risks>

  Example: <a concrete situation, in a sentence>

  - A: <what happens then>
  - B: <what happens then>

  Recommendation: <which, and why>

  Can it be undone: <what changing your mind later would cost>

  See also: <headings in this plan that explain more, split by ";">
  ```

  One decision in each question, its options lettered A, B, C in order. After a bullet list in the background, write a
  line of text before the options, or markdown joins the two lists and the page shows no options.

  Keep the labels as they are, each starting its own line: the Blockers tab of `gad serve` shows each part
  in its own place, with the options to pick from. `Example:` and `See also:` are optional. Use the first
  when the options are hard to picture, and the second when the plan has background the question relies on
  (`See also: Project Background`). `gad` refuses a new one from an agent when the user couldn't
  answer it as it's written, and says how to write it. What may be fine only gets a warning.

  For an approval, name the file to review; the options are
  `- Approve: <what happens then>` and `- Request changes: <what happens then>`. For an
  action, say why it needs the user and give the exact steps, with no options or recommendation. What to look at goes
  in **Relevant files**, or is an artifact of the question: `gad` refuses an approval that can be answered and
  has neither. Save the artifact first.
