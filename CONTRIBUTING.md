# Contributing

Open an issue first: a bug report, an idea, or a question.

## A good issue

- One thing per issue.
- A bug: `moin version`, what you did, what you expected, and what happened. Add the smallest example that shows it.
- An idea: what you need, why, and what stays out of scope.

Never post passwords, tokens, customer data, or private code. Report a security problem [privately](../../security/advisories/new).

## Local development

Install Go and [Task](https://taskfile.dev), then follow the [contributing guide](https://moin.run/docs/contributing) for the local dev tasks (`task dev:site`, `task dev:cloud`, `task dev:tui`, `task dev:web`), throwaway server setup, and tests (`task test`).

## Pull requests

- Wait for my yes in the issue. A pull request without it gets closed. A typo or a broken link is fine without one.
- One thing per pull request, and keep it small. If it is big, we agree in the issue how to split it.
- Follow `AGENTS.md` and test your change before you send it.
- Your code comes in under the license of this repository.
- A merged pull request earns a [year of moin cloud free](../../discussions/178).

## AI tools

AI tools are welcome, and I use them too. You are still responsible for every line you submit: read the diff yourself, understand how and why it works, test it end-to-end, and write the pull request description in your own plain words (with no AI attribution lines). Unreviewed AI slop gets closed on sight.

[Open an issue](../../issues)
