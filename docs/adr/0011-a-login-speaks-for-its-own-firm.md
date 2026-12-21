# 11. A login speaks for its own firm only

## Why
Each firm can bring its own login. Whoever runs a login can make it say anything,
also "this is a partner at another firm". A good signature proves which login spoke,
not that it may speak for that address.

## Decision
- The database keeps which domains belong to a firm and which login proves them. A
  session opens only when the person's firm, the domain and the login all fit.
- Our own staff write that table (`core firm-login`), after checking that the firm
  owns the domain. A firm's admin sees it and cannot change it.
- The sign-in page asks for the address and sends it in the body of a form, never in
  a link, so it does not end up in logs. An unknown domain gets the main login, so
  the answer does not say who our customers are.
- A firm's directory adds and removes people over SCIM with a key of its own, kept
  only as a hash. The key names the firm. It cannot make an admin.

## What follows
- A login is looked up the first time someone needs it, so one firm's login being
  down stops nobody else.
- A directory may deactivate a firm's last admin, because someone who left must lose
  access. Our staff then name another with `core add-admin`.
- Groups that a directory keeps cannot be changed by hand. A group that an ethical
  wall uses cannot be deleted by a directory.
- SAML is turned into OpenID Connect by Amazon Cognito. That part is proven only on AWS.
