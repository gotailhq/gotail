# Changelog

What is new in each version of GoTail, and what you have to change in your code for it.

## v0.1.2

This version makes blocks easier to work with, and improves stability.

New in the admin:

- Reworked blocks UI: now you can add a block between two others, duplicate it, or fold them all.
- Blocks have names that everybody understands, such as "Text", "Video" and "Link to a page" instead of "Rich Text", "Embed" and "Page Chooser".
- The X of a block turns red first, and removes the block with the second click to prevent accidental removals.
- Improved editing on phones: the buttons at the bottom fit in one line, and the less used ones are in a menu.

Fixes:

- Publishing from the list of pages no longer overwrites what somebody else saves at the same moment.
- What you have typed for a new author or image stays when you click beside the window.
- When a save is refused and you go on typing, your words stay in their field.
- The history has every version, also when the server stops in the middle of a save.
- The search finds everything again after a crash, and many people can use it at once on a small server.
- A deleted image is always offline, and can be deleted when the disk is nearly full.
- Sections with thousands of pages can be deleted and restored on a small server.
- On SQLite, one save that had to wait too long could block the whole site until a restart. That can't happen any more.
- When a date gets a time in your code, it stays the same day.

There is nothing to change in your code, with one exception: if your `AfterSave` changes the page itself, do that in `BeforeSave` now. Otherwise the history shows it one version later.

## v0.1.1

Small repairs after the first release. There is nothing to change in your code.

- After you have created the first account, you are signed in right away.
- A draft can be saved with a block that is not finished. Publishing asks for the rest.
- When a block is refused, only that one is red.
- Signing in without HTTPS says where to go, if your site has HTTPS.

## v0.1.0

The first release! What is in it:

- Pages with drafts, previews, reviews and a history
- Blocks that editors can add, move and remove
- Pictures that are cropped around what matters in them
- Several sites in one program
- And much, much more! Check the [docs](https://gotail.org) to see everything it can do.

Not in it yet: content in more than one language, and an admin that speaks anything but English. If you miss something else, or if something does not work, [open an issue](https://github.com/gotailhq/gotail/issues).

Until version 1.0, an update may need a change in your code. The notes of each version say which.
