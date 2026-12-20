# 0008. Passwords for locked files

A lawyer types a PDF's password once. It travels from the browser to `core` to `ingest` in one call, opens the file in memory, and is gone. It is never stored, logged, put in Temporal or sent to a model.

- **`ingest` opens the file, not `core`.** An uploaded file is untrusted, and `core` signs everyone in. `ingest` uses a child process with limits on time and memory. The password goes in through its input, because a command line can be seen by other programs.
- **`core` counts each try before it is made:** five in fifteen minutes for each file, whoever types. Many tries at once cannot pass the limit.
- **The file as received is kept** beside the unlocked copy, under `locked`. It may be evidence, and unlocking breaks a digital signature.
- **Reading then starts again as a new run**, for the person who typed the password.

Libraries: `pdfcpu` and `pdfjs-dist`, both Apache 2.0. `pdfjs-dist` also carries the Liberation fonts, which are under the GPL. The app does not ship them, and the browser uses its own fonts instead.
