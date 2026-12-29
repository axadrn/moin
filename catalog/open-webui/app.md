---
name: Open WebUI
pitch: Your own ChatGPT. Chat with Ollama or any OpenAI-compatible model.
category: AI
website: https://openwebui.com
source: github.com/open-webui/open-webui
license: Open WebUI License
image: ghcr.io/open-webui/open-webui
database: sqlite
login: "The first account you create becomes the admin."
logo: https://raw.githubusercontent.com/open-webui/open-webui/main/static/favicon.png
---

A chat app for every model you run or rent: Ollama on your own server, OpenAI, Anthropic through a compatible API, or any other. Chats and users live in SQLite, which moin backs up.

Set `files: true` in `moin.yml` and run `moin app deploy`, so uploaded files in `./data` are backed up too.
