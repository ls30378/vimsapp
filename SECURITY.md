# Security policy

## Supported versions

Only the [latest release](https://github.com/ls30378/vimsapp/releases/latest) gets security fixes. Check that the problem is still there in it, if you can.

## Report a vulnerability

Please don't open a public issue. Use GitHub's [private report form](https://github.com/ls30378/vimsapp/security/advisories/new), which only the maintainer can read.

Say which version you have (`vimsapp -version`), what happens, how to make it happen and what someone could do with it. Leave out phone numbers, names and message text, and never attach `session.db` or `messages.db` from the data folder: the first gives access to your WhatsApp account, the second holds your messages.

One person maintains vimsapp in their spare time, so an answer can take some days. Please give time for a fix before you publish the details.

## What counts

For example:

- a message, name or file from someone else that runs code, controls the terminal or reads your files
- a plugin that does more than the permissions you gave it
- the session, messages or attachments becoming readable to other users of the computer, or being sent anywhere but WhatsApp, other than by a plugin you allowed to

These are known, and not vulnerabilities:

- The session and message cache are not encrypted. Programs running as your user can read them.
- WhatsApp may restrict accounts that use unofficial apps.

Report problems in WhatsApp itself to Meta, and problems in the protocol library to [whatsmeow](https://github.com/tulir/whatsmeow).

If someone may have copied your session, remove the device on your phone under **Settings → Linked devices**.
