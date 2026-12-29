---
name: Ollama
pitch: Run open models on your own server. Llama. Qwen. Mistral.
category: AI
website: https://ollama.com
source: github.com/ollama/ollama
license: MIT
image: ollama/ollama
logo: https://simpleicons.org (CC0)
---

Run open AI models on your own server so no data leaves it. Download a model through its API, then point Open WebUI or your own app at this address. Models need memory: about 8 GB of RAM for a medium (7B) model.

Ollama has no login of its own: anyone who knows the address can use it. Run `moin password set`, then `moin app restart`. Your apps then sign in with HTTP basic auth.
