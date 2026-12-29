# Changelog

What is new in each version of GoTail, and what you have to change in your code for it.

## v0.1.3

This version is faster, makes things easier to find, and improves stability.

New in the admin:

- Reworked search: Ctrl+K shows images as pictures, tells you where a page is, and puts the best match first.
- The list of pages says when each page was changed, and by whom. You can also show only drafts, pages that wait for a review, or planned ones.
- Images are chosen from a grid. Type to search, or double-click an image to take it.
- You can upload SVGs, also animated ones.
- A new page suggests the type that most pages in its section have.

New for developers:

- An image field or block offers SVGs when you ask for them: `gotail:"formats=svg|png"` or `blocks.RegisterImageChooser("logo", "svg", "png")`.
- When your program starts, it shows at a glance where the site and the admin are. With `Debug`, every request is one line that is easy to read.

Faster:

- On SQLite, lists of pages are several times faster when many people visit your site at once.
- The menu of a large site is ready sooner, because GoTail only reads the pages in it.
- The images of a new page are made right after you publish it, so the first visitor doesn't have to wait for them.
- New projects save about twice as fast on SQLite. [Here is how to speed up yours](https://gotail.org/reference/configuration/#db).

Fixes:

- A page no longer breaks when one of its optional fields is empty.
- On an iPhone or iPad, a date is no longer emptied when you touch its field.
- A date that doesn't exist, such as 31 April, is refused instead of being saved as another day.
- Numbers are stored the way you typed them, also very long ones and those with a thousands separator.
- Two people can edit different fields of the same image, setting, account, group or site at once, and both keep their changes.
- An alt text in the list of images is saved when you leave, and saving a page waits for images that are still being uploaded.
- When you undo a deletion, everything that used the deleted thing uses it again.
- Redirects lead to the page that is there now, also after it has moved several times, and they work for deleted files as well.
- When the smaller copies of your images are missing, for example after restoring a backup, GoTail makes them again.
- Long screenshots in a text stay wide enough to read.
- The sitemap works for sites with more than 50,000 pages.
- With several servers, a new address of the front page no longer causes a 404 for a few seconds.

What to change in your code:

- Your program now stops at the start if a signal takes a model by value, such as `media.Image` instead of `*media.Image`, or if a method such as `GetContext` has the wrong form. Before, GoTail never called them and said nothing. The message tells you what to write.
- On SQLite, a transaction now waits for its turn right at the beginning. Inside of it, save only through `tx`, because a save through `db` would wait for the transaction itself. Open one that only reads with `&sql.TxOptions{ReadOnly: true}`, so that nobody has to wait for it.
- `app.Media().Storage().Save` no longer replaces a file on your disk. Delete the old file first.
- SVGs belong to Images now. The ones you already have under Documents stay there. If a document field or block of yours is for SVGs, make it one for images with `formats=svg`, and upload the file again under Images.
- A text of several lines now keeps to the size in its tag, as in `gorm:"type:text;size:200"`. One that is longer already has to be shortened before you can save it again.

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
