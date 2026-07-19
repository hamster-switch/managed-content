# Tutorial authoring

Tutorial prose is maintained manually. Create one JSON file per tutorial and
locale. Do not reuse a step ID for a different meaning after publication.

Required shape:

```json
{
  "schema_version": 1,
  "id": "configuration-subscription-guide-zh-cn",
  "version": "1.0.0",
  "locale": "zh-CN",
  "title": "配置订阅教程",
  "steps": [
    {
      "id": "stable-step-id",
      "title": "步骤标题",
      "body_md": "由维护者填写的 Markdown 正文",
      "assets": []
    }
  ]
}
```

Asset references are one of:

- Release image: `{"kind":"release","id":"stable-image-id"}`
- Site-uploaded image: `{"kind":"site","id":"content-hash-id"}`
- External image: `{"kind":"external","url":"https://..."}`

External URLs are references only. Gateway implementations must perform
per-hop SSRF checks and serve a validated local proxy-cache URL; browsers must
not receive the external URL directly.
