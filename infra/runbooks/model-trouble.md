# Calls to a model fail
**People notice:** answers fail or end early. Long jobs wait and go on by themselves.

**First**
1. Dashboard *models*: `busy` means the provider refuses for now, `failed` means an error.
2. One model or all? One kind of work or all?

| You see | Do |
|---|---|
| `busy`, one model | Our quota is used up. Ask for more, and lower how many steps run side by side. |
| `failed`, all models | The provider or the way to it. Look at the provider's status page. |
| `failed` since a release | A changed route or prompt. Put back the routing file from before. |

A route may name a fallback model. Only models that run in India and passed our tests
may be used, also in an emergency.
