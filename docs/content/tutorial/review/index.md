---
title: Let somebody else publish
description: Yann writes, Ada decides. Nobody has to hand over their password.
meta:
  title: Drafts, reviews and approval for editors
  description: An editor submits a story, and a moderator publishes it or sends it back with a comment. There is no code to write, it is all in the admin.
weight: 6
also: workflow approval moderation roles draft schedule publish later set time
thing: stamp
things: [key, pencil, stamp, clock, book, buoy]
---

Yann has started at the paper. He may write as much as he likes, but Ada wants to read it before it goes online. There is no code in this chapter: all of it is already in the admin.

## Give Yann an account

In the admin, open **Users** and press **New user**. Enter his name, his e-mail address and a password, and leave the group as it is: **Editor**.

| Group | May |
|---|---|
| Viewer | look at everything, and change nothing |
| Editor | write pages and submit them, look after snippets, pictures and documents |
| Moderator | all that, and publish: their own pages and those of others |
| Admin | everything, accounts and settings included |

GoTail sends no e-mail. Give Yann the address of the admin and his password yourself; he can change it in his profile.

## Yann writes a story

Sign in as Yann, in a private window for example. He sees less than you do: no users, no settings, and below his story no way to publish. What he has is **Submit for review**, with room for a note.

> [!NOTE]
> **Yann needs an image, too.** He has been at the fish market this morning.
>
> [fish-market.jpg](fish-market.jpg)

![Yann submits his story, with the note: The picture is from Tuesday. Is the title too long?](submit.webp)

## Ada decides

Your dashboard shows what is waiting, and so does the number beside **Pages**. Open the story.

![The story with Yann's note, and the buttons Approve and publish, See what changes, and Send back.](review.webp)

**Approve and publish** puts it online. **See what changes** compares it with what visitors see now. **Send back** returns it with a comment, and Yann finds it on his dashboard.

Yann may go on writing while his story is waiting. Then you are told that it has changed, so nobody approves what they have not read.

## Publish later

The story about the fish market should be online on Monday morning, and nobody wants to get up for that. So do not approve it now. Open the menu beside **Save draft**, choose **Publish later**, and then a day and a time. If the story is online already, choose **Unpublish** there first.

![The story says: Goes live in 2 days. Below that are the exact time, who has set it, and the buttons Publish now, Change time and Cancel schedule.](later.webp)

The story, the list of pages and the dashboard count down until then. Everybody sees the exact time in their own time zone. It is that of the browser, unless they choose another one in their profile.

If somebody edits the story before that, it no longer goes live by itself, because nobody has approved the new version. The message after the edit says so. For those who may publish, it has a button, **Schedule again**, that sets the same time once more.

## Who did what

The last 50 saves of a page are in its **History**. Compare two of them, or bring an old one back, also a draft that somebody has discarded. Who has changed what in the whole admin during the last seven days is in **Settings**, under **Audit log**. Both can go back further: see [RevisionMaxPerObject](../../reference/configuration.md#revisionmaxperobject) and [AuditRetentionDays](../../reference/configuration.md#auditretentiondays).

## Get something back

Before you delete a picture or an author, the admin names the stories that show it. Pages, pictures and documents go to the trash bin when somebody deletes them, a page with everything below it. So do your authors, because they have a `DeletedAt`. **Undo** in the message brings them back at once. Later, press **Trash bin** above the list, and then **Restore**. Everything goes back to where it was, and a story that was online is online again.

When somebody replaces the file of a picture or a document, the old one stays as well. **History**, beside **Replace file**, shows all the earlier ones and brings one back.

After 30 days they are gone for good. You can [change that](../../reference/configuration.md#trashretentiondays), or [do without a trash bin](../../reference/configuration.md#disabletrash).

## What you have now

A newspaper with a proper newsroom. The four groups are only a beginning: you can [change them and add your own](../../guides/permissions.md).
