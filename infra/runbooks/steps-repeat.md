# Steps of long jobs repeat
**People notice:** a file stays on "Reading pages…", or a table does not fill.
Nothing is lost: each step can be repeated.

**First**
1. Dashboard *jobs*: which step? The name says the service.
2. That service's logs for the same minutes.

| Step | Likely cause |
|---|---|
| `ExtractText` | A file that breaks the reader. It is tried a few times and then given up. Many at once: too little memory. |
| `Store` | Search or the embedding model is away. |
| `erasing-` or `EraseWork` | Go on with *erasing-late*. |
| Steps with a model | Go on with *model-trouble*. |

**Do not** end jobs in Temporal by hand. The app would show them as running for ever.
