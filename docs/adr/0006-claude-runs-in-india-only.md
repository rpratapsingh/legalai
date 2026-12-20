# 6. Claude runs on the India route only

**Decision.** The Claude adapter uses Bedrock's `bedrock-runtime` endpoint, and `modelgw` refuses to start with a Claude model whose name does not begin with `in.anthropic.`

**Why.** Client data must stay in India. Bedrock's newer endpoint, `bedrock-mantle`, offers Mumbai only with global routing, which can process a request in any region. A name is easy to get wrong in a settings file, so code checks it rather than a person.

**Cost.** The India route gets new models later than the global one. In December 2026 it is reported to have Opus 5, Sonnet 5 and Haiku 4.5, and not the 5.5 models. That list comes from news reports and must be checked in our own AWS account.

**The SDK stays on version 1.** Version 2 sends an API version that models numbered 4.6 and lower refuse on Bedrock, and Haiku 4.5 is one of them.

**Not proven yet.** The adapter is tested against recorded replies. It has never talked to Bedrock. Embeddings on Bedrock are not built.
