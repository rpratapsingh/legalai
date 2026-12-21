# 0014. A password, Microsoft or Google, as each firm is set up

A firm without a login of its own can use an email address and a password, a Microsoft account or a Google account. Our staff set which, for each firm. A firm with its own login (ADR 0011) keeps only that, so someone who has left cannot come back in with an old password.

**Passwords**
- Amazon Cognito keeps them, in Mumbai. People type them on Cognito's page, so we never see one. Nobody can sign up by themselves: a firm's admin adds the person and sends an invitation.
- **A code from an app is off at first. A firm's admin can turn it on.** Cognito can insist on a code only for a whole pool, so there are two pools. A sign-in from the second one proves that the code was asked. Moving a firm between them means a new invitation for each person, and the screen says so first.

**Microsoft and Google** are asked directly.
- **An address alone proves nothing there.** Anyone can create a Microsoft tenant and give an account any address in it. So a login counts only with the firm's own tenant ID or Google Workspace domain, which our staff check and enter (`core firm-way`). Private Microsoft accounts can never be allowed.
- Within its own tenant, a firm's Microsoft admin decides who has which address. We trust that, as we trust a firm's own login.

**A service in front of several logins must say which one was used.** Until now we took the word of the person's browser for that. A firm's own login behind Cognito could have spoken for another firm. No firm was set up that way yet.

**What the page gives away.** An unknown address goes to the ordinary password page. An address of a firm with its own login, or with the code turned on, goes elsewhere, so a stranger can learn that much. A refused sign-in always reads the same.

**Not proven yet.** Tests use stand-ins with real redirects and signed tokens. Cognito, its emails, Microsoft and Google themselves need accounts, which we do not have.
