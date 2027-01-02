# Changelog

What is new in each version of GoTail, and what you have to change in your code for it.

## v0.1.6

New in the admin:

- When somebody deletes the page that you're writing on, a button brings it back from the trash bin, and your edits stay. Before, you only read that they couldn't be saved. It works for entries, pictures and documents, too.
- Where editors choose an author or another entry, they read "None chosen" and "Choose". Before, it was "No snippet chosen" and "Choose snippet", a word that only developers know.
- When a slug is taken, the message says which one: Another page here already uses the "about-us" slug.

New for developers:

- `db.Where("authors", ada).Find(&stories)` finds all stories with Ada in their list of authors. With `[]models.Author{ada, bo}` it finds those by one of the two, and with `db.Not("authors", ada)` all others. A list of choices works the same way, `db.Where("topics", "News")`, and so does a single author, `db.Where("author", ada)`. You can ask like this for pages, snippets, settings, accounts, pictures and documents.
- The value can also be a query: `db.Where("authors", db.Model(&models.Author{}).Where("town", "Odesa")).Find(&stories)` finds the stories with an author from Odesa.
- All this works in an API of its own, too. For everything except pages, add one line after `gorm.Open`: `db.Use(core.Plugin{})`, from `gotail.org/core`.
- Your database has a new table for that, `gotail_references`, and triggers that keep it up to date. So it makes no difference who changes a list: your site, another program, or you with SQL.
- The `db` that you give to `gotail.New` does exactly the same as `app.DB()` now, so use the one that you have at hand.
- GoTail tries the filters of your snippets when the program starts. If there is a mistake in one, the program stops and names it: `the filter “Without a portrait” of models.Author: no such column: portait`. Before, an editor found out.

Faster:

- To find the stories of an author, the database no longer reads all of them, neither for a list of authors nor for a single one. The filters in the admin gain from that, too.

Fixes:

- `BeforeSave` comes before anything is locked now, also when you save a page together with its author or with other rows. Before, a signal that saved something itself got "database is locked" on SQLite, and with few connections the site could stand still.
- When your code uploads a picture with `db.Create`, it no longer keeps a connection to the database busy until the file is stored.
- `db.Save` with a new account that has an ID already calls `BeforeSave` once, and no longer twice.
- When a template shows an entry with `{{.Author.HTML}}` or a page with `{{.Related.Get}}`, the blocks inside know who visits which page. Before, a block that greets its visitor by name took everybody for a stranger there, and one that lists the newest stories took them from your first site.
- A block that shows an entry which shows itself again appears without the repetition. Before, the whole block was missing.
- Two pages that show each other through a block with a method `RenderPublic` no longer crash the program.
- A page type can have rows of its own like any GORM model: `Comments []Comment`. Before, the program didn't start without the tag `gorm:"foreignKey:StoryID"`, and not at all with `constraint:OnDelete:CASCADE`.
- A table of yours can refer to a story with `Story Story`, and needs no tag for that. Before, `db.AutoMigrate(&Comment{})` gave GoTail's table of all pages the fields of a story, unless you had written `gorm:"-:migration"`.
- On SQLite, a transaction that your signal begins with its own `ctx` waits for its turn. Before, it could end with "database is locked" when somebody else saved at the same moment.
- When two people save the same entry at the same moment, the search finds the newer text. Before, it could have the older one for up to an hour.
- `db.Where("authors = ?", ada.ID)` is an error that says what to write, when `authors` is a list. Before, it found nothing.
- When your code changes a field that isn't in the form, such as the tickets that are left, that stays, also when somebody saves or publishes the page in the admin at the same moment. Before, the older value could come back.
- A planned page goes online with what your code has changed in it right before. Before, the older content could come back.
- When `BeforeSave` changes something during a `db.Update` and the database refuses it, nothing is stored. Before, the half of it was: the new name of a product, but not the code that your signal makes of it.
- `db.Model(&book).Update("authors", list)` works for a snippet. Before, it could store something that nobody could read any more, and then the entry could not be saved again either.
- `db.Updates(&story)` works with a story that has only its ID and the fields to change, also when the page is online. Before, it ended with an error about `Live`.
- A story and its author can know each other, with `Author *Author` in the story and `Stories []Story` in the author. Before, `db.AutoMigrate` ended with an error on SQLite.
- With `constraint:OnDelete:CASCADE` in a comment, PostgreSQL deletes the comments together with their story also when the story has a list of them. Before, they stayed.
- When the content of a block no longer fits its struct, visitors don't see the block. Before, it stood there with empty fields. Editors can save such a page as a draft, and read what to do when they publish it. Before, they could not even save a new title.
- When the connection breaks just while a page is saved, the next save simply works, also with a new block. Before, a dialog could say that you had changed the page in another window, and "Keep my edits" gave you the new block twice.
- When a visitor has left before anything was changed, the log no longer warns of a lost change.
- On a narrow phone, a date with a time shows all of its parts and the button for the calendar, in a block and when you publish a page later. Before, AM or PM was cut off and the button was gone.

What to change in your code:

- The functions `blocks.Register…` in the table below are gone. Write a struct instead. Its fields take the same types and tags as those of a page:

  ```go
  // before
  blocks.RegisterNumberBlock("stars", blocks.NumberInt, blocks.NumberParams{Min: blocks.F64(1), Max: blocks.F64(5)})

  // now
  type Stars struct {
  	Given int `gotail:"min=1,max=5"`
  }

  func (Stars) Type() string         { return "stars" }
  func (Stars) TemplatePath() string { return "templates/blocks/stars.html" }
  ```

  In its template, `{{.}}` becomes `{{.Given}}`. Without a template, `{{.Body.HTML}}` leaves the block out. In an API, or when your page draws its blocks itself, you don't need one. Editors have to fill in such a field. If it may stay empty, make it a `*int`. [Blocks](https://gotail.org/reference/blocks/#struct) shows one with an author, a menu and a logo.

  This is what becomes of each of them:

  | Before | Now | In the template |
  |---|---|---|
  | `RegisterNumberBlock` | `Given int` | `{{.Given}}` |
  | `RegisterChoiceBlock` | `Align Align`, a type with [Choices](https://gotail.org/reference/fields-and-tags/#a-type-with-choices) | `{{.Align}}` |
  | `RegisterMultipleChoiceBlock` | `Days []Day` | `{{range .Days}}` |
  | `RegisterPageChooser` | `Story page.Ref[Story]` | `{{.Story.Get.Title}}` |
  | `RegisterSnippetChooser` | `Author snippet.Ref[Author]` | `{{.Author.Get.Name}}` |
  | `RegisterImageChooser` | `Logo media.ImageRef` with `gotail:"formats=svg"` | `{{.Logo.HTML "width-600"}}` |
  | `RegisterDocumentChooser` | `Prices media.DocumentRef` with `gotail:"formats=pdf"` | `{{.Prices.HTML}}` |
  | `RegisterRichTextBlock` | `Text richtext.RichText` with `gotail:"features=bold"` | `{{.Text.HTML}}` |
  | `RegisterStreamBlock` | `Side streamfield.Schema[SideBlocks]` | `{{.Side.HTML}}` |
  | `RegisterRegexBlock` | `Number string`, [checked in Go](https://gotail.org/guides/blocks/#say-what-is-wrong) | `{{.Number}}` |

  What editors have entered in such a block isn't carried over, and visitors don't see the block until somebody has filled it in again.
- `blocks.RegexBlock` is gone as well, for the same field.
- In the JSON of a block, a chosen author is stored as its ID, `"author": 7`, like a picture or a page. Before, it was `{"snippet_type": "authors", "snippet_id": 7}`. Editors have to choose the authors in existing blocks again, and until then visitors see those blocks without them. Lists of authors stay as they are.
- `streamfield.BlockView` has `SnippetTable` in place of `SnippetTypes`.
- `RoomID *uint` with a `Room *Room` beside it is no longer in the form, where editors saw a number and could type that of a room that doesn't exist. If you want it back, name it in `EditFields`.
- `richtext.Only` and `richtext.Without` are gone. For a field there are the tags `gotail:"features=bold|link"` and `gotail:"without=table"`.
- The program doesn't start when a tag asks for something that is no extension, such as `gotail:"formats=*.pdf"`. Write `formats=pdf`. Before, editors could choose nothing in such a field.

## v0.1.5

New in the admin:

- The search above a list of snippets looks at all texts of an entry, also at those that the list doesn't show. Entries with the word in their name come first.
- A list of snippets can have filters, such as the status of an order, its customer or the days when it came in. They work together with the search, and the address of the list has them, so you can bookmark it or send it to a colleague.

New for developers:

- Redirects work with GORM: `db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/about-us", PageID: &team.ID})`. So do `Save`, `Update` and `Delete`. GoTail checks each one as the admin does, and says in the error what is wrong.
- Sites work with GORM in the same way: `db.Create(&page.Site{Hostname: "sea.example.com", RootPageID: sea.ID})`. A new or changed site is known to the running program at once, and there is always exactly one default site.
- `db.Select("Children").Delete(&story)` deletes a page with everything below it.
- `Below` finds the pages below another one, at any depth: `db.Scopes(news.Below).Find(&stories)`.
- Reviews work with GORM: `db.Create(&page.Review{PageID: story.ID, SubmittedBy: ada.ID})` asks for one. Set its `Status` to `page.ReviewApproved` and save it, and the page goes online.
- Accounts work with GORM: `db.Create(&auth.User{Email: "ada@example.com", Password: "…", Role: "editor", IsActive: true})`. GoTail stores only the hash of the password, checks the account as the admin does, and calls your signals.
- Groups work with GORM, together with their permissions: `db.Create(&rbac.Role{Name: "press", Permissions: []rbac.Perm{rbac.PermAdminAccess, rbac.PermPageView}})`. A change counts at once.
- The search is a part of your query now: `db.Scopes(search.For("ferry")).Where("live").Limit(20).Find(&stories)`. You get whole stories, the best match first, and can add a condition, an order or a `Count` as in any other query. It finds snippets, pictures and documents, too.
- The blocks of a page are your own structs: `for _, block := range story.Body.Blocks() { if box, ok := block.(*models.FactBox); ok { box.Title = "The Marie" } }`, and then `db.Save(&story)`. With `story.Body.SetBlocks(list)` you can sort them or take one out.
- `gotail:"nosearch"` keeps a field out of the search, such as notes that only editors should see. Until now visitors could find a page by them.
- Snippets and settings that your code saves with GORM count like those from the admin: your signals are called, and the search and your visitors see the change at once. The same goes for the title or the alternative text of a picture.
- Give a snippet Go's own `String` method, and its entries are called by that in the whole admin: `func (o Order) String() string { return o.Number + ", " + o.Customer }`. Without it, that is still the first column of the list. If one of your snippets has this method already, check that it returns a good name.
- `Filters` puts filters above the list of a snippet: `func (Order) Filters() []snippet.Filter { return []snippet.Filter{{Field: "Status"}, {Name: "Overdue", Where: overdue}} }`. The type of a field says what editors can choose from, and `Where` is a scope of GORM.
- `Open` gives you the file of an image or a document: `file, err := ferry.Open()`.
- A `page.BasePage`, such as the one that a signal gets, can be changed, moved, taken offline and deleted with GORM like a page of its own type.

Faster:

- With `search.For`, a search on your site takes 5 queries instead of 27, and about a hundredth of the memory for a frequent word.
- A section with 3,000 pages is out of the trash bin again in a tenth of a second, and no longer in two and a half. Deleting it takes less than half of the time.

Fixes:

- In the search of the admin, all entries of a type without a `Name` or `Title` were called the same, such as "Orders". Now each has the name that it has in its list.
- Templates and static files whose names begin with `_` or a dot, such as `templates/_card.html`, are in the program now. Before, you saw them on your own computer, and they were missing on the server.
- `db.Model(&page.BasePage{}).Where(…).Update("published_at", nil)` takes a page offline. Before, it changed only the date, and the page stayed online.
- A `BeforeSave` signal may save something itself when your code creates or changes a page with GORM. Before, SQLite answered "database is locked" after five seconds, and with PostgreSQL the program waited forever if that was another page.
- When your code saves something in a transaction, the signals come after it, and only for what is really stored. Before, `AfterPublish` could tell of a page that never went online, and on SQLite a signal couldn't save anything there.
- A signal may save the thing that it was called for, and isn't called for that again. Before, it called itself a thousand times, or for ever without `WithContext(ctx)`.
- `db.Model(&models.Story{}).Where(…).Update("author", ben.ID)` changes the author of all these stories. Before, it changed nothing when several stories had an author already, and said that it had worked. The same goes for every other optional field.
- A `BeforeSave` signal can ask the database when your code saves a page or a file, also when `SetMaxOpenConns` limits the connections. Before, the whole site could stand still until you started it again. That can still happen if you save a page together with other rows, such as an author from `Preload`.
- Saving a writer together with their stories from `Preload` no longer stores the stories again as they were read. Before, that took back what an editor had changed in them meanwhile.
- `db.Model(&stories).Update(…)` also changes the stories in your list. Before, a later `db.Save(&stories)` took the change back.
- `db.Select("*").Where("version = ?", 3).Updates(&story)` stores a page only if the condition is true. Before, it always stored it.
- A page type can have a list of rows, such as ``Comments []Comment `gorm:"foreignKey:StoryID"` ``, and `db.AutoMigrate(&Comment{})` works with it. Before, that was a syntax error.
- An import of pages with `OnConflict{DoNothing: true}` says in `RowsAffected` how many are new. Before, it counted all of them.
- When an entry that others use is in the trash bin, their lists say `#7` instead of a bare 7.
- The dates above the audit log say the year when it isn't this one.

What to change in your code:

- `Embed` is gone from `gotail.Config`, and `main.go` no longer has anything to do with packing. Take out three things there: the line `Embed: files`, the import `"embed"`, and `var files embed.FS` with the line above it. Then put this into a new file, `embed.go`:

  ```go
  package main

  import (
  	"embed"

  	"gotail.org"
  )

  //go:embed all:templates all:static
  var files embed.FS

  func init() { gotail.Embed(files) }
  ```
- You can update to this version from v0.1.4. A site from before that says so and changes nothing: start it once with v0.1.4 (`go get gotail.org@v0.1.4`), and then with this one.
- `app.Pages()`, `app.Redirects()`, `app.Media()`, `app.SiteRoot()` and `request.Pages()` are gone, because GORM does all of it now, with `app.DB()` or `request.DB()`:
  - Pages, redirects and sites are created, changed and deleted with `db.Create`, `db.Save`, `Update` and `db.Delete`.
  - `DeletePage(ctx, &news.BasePage, true)` is `db.Select("Children").Delete(&news)`.
  - `SavePage(ctx, &story)` kept the change of an online page as a draft. That is `db.Scopes(page.Revision()).Save(&story)` now, and `db.Save(&story)` puts it online.
  - `GetDescendants(ctx, &news.BasePage)` is `db.Scopes(news.Below).Order("path").Find(&stories)`.
  - `SiteForHost(ctx, host)` is `db.Where("hostname = ? OR is_default_site", host).Order("is_default_site").First(&site)`. Here `host` has no port, such as `old.Hostname()` of a `url.URL`.
  - `Submit`, `Approve` and `SendBack` are `db.Create(&review)`, and `db.Save(&review)` with another `Status`.
  - `app.Media().Storage().Get(ctx, ferry.File)` is `ferry.Open()`.
- `Items`, the list with the JSON of each block, is now `Blocks()`, a list of your structs: `switch b := block.(type)` takes the place of `switch item.Type` and `streamfield.Decode`, and `streamfield.Encode(block)` gives you the JSON that was in `item.Value`. In a template, `{{if .Body.Items}}` is now `{{if .Body.Blocks}}`. What is in the database stays as it is, also blocks whose type is no longer in your code.
- `app.Search()` is gone. Use `search.For` in a query, as above. It gives you your own types, so a template shows `{{.Summary}}` or another field where it had `{{.Snippet}}`. It finds what has every word. Before, one of them was enough, except with the search of PostgreSQL.
- `SearchFields` is gone, because the search above a list looks at all texts of an entry now. Take the method out of your snippets. For a field that it shouldn't look at, there is `gotail:"nosearch"`.
- A signal that begins with `After` comes after your transaction now, and no longer in the middle of it. If the rest of the transaction needs what it does, call that function yourself.
- With PostgreSQL, `tx.Statement.ConnPool` is no longer a `*sql.Tx` inside of a transaction. For a library that needs one, write `tx.Statement.ConnPool.(interface{ SQLTx() *sql.Tx }).SQLTx()`.
- `app.CreateSuperuser` is gone. Create an `auth.User` with `IsSuperuser: true` and `IsActive: true`.
- `BeforeSave`, `AfterSave` and `AfterDelete` are now also called for snippets and settings that your own code saves or deletes. If you call your function yourself there, take that out. With `UpdateColumn`, or `SkipHooks` in the session, GORM leaves them out for these tables.
- An import that changes accounts, redirects or sites which are there already, with `OnConflict` by their email or their old path, is refused now. Read the row, change it and save it. `OnConflict{DoNothing: true}` still works.
- Your code can no longer store an account without a password, with an address that isn't one, or in a group that doesn't exist. It can't delete a group that accounts still use, or the last superuser.

## v0.1.4

This version lets editors duplicate pages and replace files, makes blocks as easy to write as pages, and improves stability.

New in the admin:

- You can duplicate a page, in the menu beside "Save draft" or in the list of pages, there also several at once. The copy is a draft with the same content, including the SEO and social texts.
- The address of a new page follows its title until you publish the page for the first time or add another one below it, unless you have typed an address yourself.
- When you choose a page, the list starts in the section of the page you are editing.
- When you choose a snippet and it isn't there yet, "New entry" opens a form that begins with what you searched for.
- The block "Link to a page" offers only published pages. A draft that you have already chosen stays.
- "Replace file" gives an image or a document another file. Every page shows the new one right away, and old links lead to it.
- "History" beside it shows the earlier files of an image or a document, and brings one back.
- Before you delete something, the admin names it and says in plain words what will happen.
- When you delete a page, redirects to it stay in the list and say that the page is in the trash bin. They work again when it is back.

New for developers:

- You write a block like a page now: a struct whose fields are its form, and a template. It can have everything that a page can have, such as a picture, a menu or a link to a page. In Go you add one with `story.Body.Append(FactBox{Title: "The Marie"})`. [Here is how](https://gotail.org/tutorial/blocks/#say-which-blocks-there-are).
- A field can be a menu of fixed values: give its type a method `Choices()`. For several of them, write `Topics []Section`, and an editor gets a box to tick for each. [Here is how](https://gotail.org/reference/fields-and-tags/#a-type-with-choices).
- A field can be a link to another page: `Related *page.Ref[Story]`. The editor picks the page, and the link disappears when that page goes offline. [Here is how](https://gotail.org/reference/fields-and-tags/#pagerefstory).
- A field can be a list of images, documents, snippets or pages, such as `Gallery []media.ImageRef`. An editor adds several at once and drags them into order. [Here is how](https://gotail.org/reference/fields-and-tags/#lists-of-pictures-snippets-or-pages).
- For tags, write `gotail:"tagby=Title"` at a list of snippets. An editor types them, gets suggestions, and adds new ones with Enter. [Here is how](https://gotail.org/reference/fields-and-tags/#tagby).
- Images and documents are stored with plain GORM now: `db.Create(&media.Image{Title: "The ferry", Upload: file})`. The file goes into your media folder, and the database only remembers where it is. To replace the file, set `Upload` again and save. Every page shows the new one, and old links lead to it. [Here is how](https://gotail.org/guides/code/#store-a-picture).
- The search knows right away when your code stores or deletes an image or a document. Before, that could take up to an hour.
- The trash bin works with GORM, too. `db.Delete(&ferry)` puts an image or a document into it with the file, as it does with a page. `db.Unscoped()` finds what is there, `Update("deleted_at", nil)` brings it back, and `db.Unscoped().Delete(&ferry)` deletes it for good. [Here is how](https://gotail.org/guides/code/#get-something-back).
- A snippet goes to the trash bin when its type has a field `DeletedAt gorm.DeletedAt`, whether somebody deletes it in the admin or your code does. Without that field it is gone right away.

Faster:

- A program that has its templates packed in no longer looks for them on the disk, unless their folder is there when it starts. On a Windows server, a page with many blocks is made about three times as fast.
- Deleting a section of 3,000 pages takes less than half a second instead of two, and restoring it about three and a half instead of five.
- Emptying a trash bin with 1,000 pages and 200 images is about twice as fast, and five times as fast on PostgreSQL.
- The admin asks the database less. Opening, saving or publishing a page in which many images, documents and pages are chosen takes about a third fewer queries.
- With PostgreSQL, your program starts in about two thirds of the time.

Fixes:

- What you have typed in a dialog, such as the one for a new entry, is no longer lost when you press Back or take another image. The admin asks first.
- Ctrl+S in the form of a new entry saves that entry, and not the page behind it.
- When your session ends while a dialog is open, the dialog works again as soon as you have signed in.
- If a group may not take pages offline, its members no longer see "Delete" on published ones.
- When you delete a page that waits for a review, it is gone from the dashboard at once. Redirects and sites show right away when a page gets another name.
- When your code deletes an image or a document, the pages that show it change right away. Before, they had a broken image for up to a minute.
- `{{if .IsSold}}` is false when an optional switch, such as `IsSold *bool`, is off. Before, it was true as soon as somebody had saved the page.
- A draft keeps what an editor chooses in a field whose type has a `Value` method of its own.
- `db.Model(&story).Where("featured = ?", false).Delete(&models.Story{})` deletes only this one story, as with GORM alone. Before, it deleted all that met the condition.
- If your API is a program of its own and uses SQLite, the second page of a list is no longer empty when you read it with the same query as the first.
- With `SkipDefaultTransaction` and SQLite, you can change a page twice with the same query, such as `q := db.Model(&story)`. Before, the second change was lost, and nobody could save anything until a restart.

What to change in your code:

- `blocks.RegisterStructBlock` is gone. Write a struct with the same fields instead, and let it name its template. There `{{.title}}` becomes `{{.Title}}`, and the rest is as on a page: `{{.Text.HTML}}` for a rich text, `{{.Author.Get.Name}}` for an author. Your content stays, because `Title` is stored as `title`, and `ReadMore` as `read_more`. If a name was written in another way, say it with a tag: `json:"readMore"`.
- In a block, a field has to be filled in before the page goes online, as on a page. If it may stay empty, make it a pointer, such as `*string`.
- `streamfield.Block` has only the method `Type()` now. For any block, `streamfield.MetaOf(block)` and `streamfield.Validate(block)` give you what `Meta` and `Validate` say. Your own blocks can keep both, and they no longer need `Describe` or `streamfield.RegisterBlock`.
- A block of yours without `json` tags stores its field `DaysLeft` as `days_left` now. GoTail still finds what is stored already. If a script or a front end of yours reads the old name, give the field the tag `json:"DaysLeft"`.
- If the type of a field has a method `Choices` for something else, such as `Choices() []string`, give that another name. GoTail makes a menu of `Choices` now, and the program doesn't start when it has another form.
- The program does not start when a tag does nothing for its field, such as `gotail:"max=80"` on a text. Take the tag out. For a text it is `gorm:"size:80"`.
- `page.PageQuery` takes `IDs []uint` in place of a single `ID`, and has no `NotIn` any more. `PageList` leaves out the hidden page above all others by itself.
- `streamfield.BlockView` has no `LiveOnly` any more, because blocks offer only published pages now. Take it out if a block of yours sets it.
- `app.Media().UploadImage` and `UploadDocument` are gone. Put the file into `Upload` instead, and create the image or the document with GORM. `SaveImage` and `SaveDocument` are gone too: use `db.Save`. It calls your signals when there is a new file, and not for a new title.
- An image or a document can't be created without a file any more. Put one into `Upload`.
- `request.Media()` is gone. `request.DB()` does all that it was for.
- To keep the trash bin for a type of snippets, give it a field `DeletedAt gorm.DeletedAt`. Without it, an entry is gone right away now, also in the admin.
- A project without pages has a trash bin only when one of its snippets has a `DeletedAt`. Without a trash bin, images and documents are gone right away as well.
- The trash bin is empty after the update. Restore what you still need before that.
- What is in the trash bin stays in its table now, with a time in `deleted_at`. GORM leaves it out by itself. If you read `gotail_pages`, `gotail_images` or `gotail_documents` with SQL of your own, add `WHERE deleted_at IS NULL`. The views of your page types, such as `page_models_story`, have only what is not deleted. If a view of your own in PostgreSQL uses one of them, drop it before the update, and create it again after it.
- Rows of your own tables that refer to a page, an image or a document stay as they are while it is in the trash bin. What you have set with `OnDelete` happens when it is gone for good.
- `clause.Returning{}` is refused when you change or delete pages, images and documents, because GoTail does that itself. Read them with `Find` first.
- `db.Delete` needs the type of a page, such as `db.Delete(&models.Story{}, 12)`. For a `page.BasePage`, such as the one that a signal gets, call `app.Pages().DeletePage`.
- A page type, or a model of your own for images or documents, can't have a field `DeletedAt` of its own any more, because GoTail has one now.
- If several programs use your database, such as two servers or an API of its own, stop all of them before the first one starts with this version. One that still has v0.1.3 can't upload or delete anything any more.
- If your code deletes snippets that have a `DeletedAt`, they are in the trash bin now, and gone for good after 30 days. The same goes for those that it has deleted in the 30 days before the update. Older ones stay in your table, and GoTail leaves them alone. If nothing in the trash bin should go by itself, set `TrashRetentionDays` to `-1`.

## v0.1.3

This version is faster, makes things easier to find, and improves stability.

New in the admin:

- Reworked search: Ctrl+K shows images as pictures, tells you where a page is, and puts the best match first.
- The list of pages says when each page was changed, and by whom. You can also show only drafts, pages that wait for a review, or planned ones.
- Images are chosen from a grid. Type to search, or double-click an image to take it.
- You can upload SVGs, also animated ones.
- A new page suggests the type that most pages in its section have.

New for developers:

- Pages work with plain GORM now: create, change, move and delete them with `db.Create(&story)`, `db.Save(&story)` and `db.Delete(&story)`. Visitors see it right away, and your signals run. [Here is how](https://gotail.org/guides/code/#create-a-page).
- `PublishedAt` puts a page online: now, or at a time that is still to come. `ParentID` says which page it goes below.
- Your API can be a program of its own. It needs only your `models` folder and the same database, and your site and its search show at once what it saves. [Here is how](https://gotail.org/guides/api/#make-it-a-program-of-its-own).
- `db.Scopes(page.Revision())` saves a change to a page without showing it to visitors, so that an editor can check it first. `db.Scopes(page.Revision(7))` reads an older state of a page.
- A page type needs only two methods now, `ContentType` and `TemplatePath`. Leave out `AllowedParentTypes` and `AllowedChildTypes` unless you want a rule, and the tag `gorm:"embedded"` as well.
- The new signal `AfterUpdate` runs when a page that is online has changed.
- An image field or block offers SVGs when you ask for them: `gotail:"formats=svg|png"` or `blocks.RegisterImageChooser("logo", "svg", "png")`.
- A block that you write as a Go type names its template with `TemplatePath()`, just like a page, and so does a snippet. `RenderPublic` is optional now.
- When your program starts, it shows at a glance where the site and the admin are. With `Debug`, every request is one line that is easy to read.

Faster:

- When many people visit your site at once, it answers more than twice as many of them per second on SQLite, and about one and a half times as many on PostgreSQL.
- Saving, changing or deleting many pages from code takes a fraction of the time: 1,000 pages in less than half a second.
- On SQLite, lists of pages are several times faster when many people visit your site at once, and searching takes about a third less time.
- Long pages open as fast as short ones in the admin. With 30 blocks that is about twice as fast as before, with 100 blocks four times.
- The menu of a large site is ready sooner, because GoTail only reads the pages in it.
- The images of a new page are made right after you publish it, so the first visitor doesn't have to wait for them.
- New projects save about twice as fast on SQLite.
- Large photos, documents and long pages need less memory, so GoTail runs better on a small server.

Fixes:

- A page no longer breaks when one of its optional fields is empty, and a template can compare such a field: `{{if eq .Tone "calm"}}`.
- Text that you paste from Word, Excel, Google Docs or a website keeps its lines and lists, and only real addresses become links.
- Empty lines, several spaces and signs such as * look the same on your site as in the editor.
- You can type a date the way you write it, such as 3/1/2026 or 3/1/26. One that doesn't exist, such as 31 April, is refused instead of being saved as another day.
- On an iPhone or iPad, a date is no longer emptied when you touch its field.
- Numbers are stored the way you typed them, also very long ones and those with a thousands separator. A price that you paste keeps its decimals.
- Ctrl+S and the other shortcuts work with every keyboard layout, such as Ukrainian or Greek.
- Two people can edit different fields of the same image, setting, account, group or site at once, and both keep their changes.
- An alt text in the list of images is saved when you leave, and saving a page waits for images that are still being uploaded.
- When you undo a deletion, everything that used the deleted thing uses it again, also in your own tables. If something can't come back, you can read why.
- The history keeps what a reviewer has decided, also when their account is deleted.
- Redirects lead to the page that is there now, also after it has moved several times, and they work for deleted files as well.
- When the smaller copies of your images are missing, for example after restoring a backup, GoTail makes them again.
- Long screenshots in a text stay wide enough to read.
- The sitemap works for sites with more than 50,000 pages.
- With several servers, a new address of the front page no longer causes a 404 for a few seconds.
- A rare problem in SQLite could stop all saves until a restart. GoTail comes with a newer version that doesn't have it.
- When your own code, storage or cache fails, the rest of the site keeps running. Visitors see the page for errors, and the log says where it happened.
- When a field gets another type in your code, its content stays, or your program tells you at the start what doesn't fit.

What to change in your code:

- `AfterPublish` runs only when a page goes online now, no longer for every change. If your code has to hear of changes as well, register it with `hooks.AfterUpdate` too.
- A page type can't have a field of its own called `PublishedAt` or `ParentID` any more, because every page has them. Give yours another name, and keep its content with the tag [`was=`](https://gotail.org/guides/changes/#rename-a-field).
- A block that you have written as a Go type has to name its template now, and so does a snippet: `func (Countdown) TemplatePath() string { return "templates/blocks/countdown.html" }`. GoTail no longer finds it by the name of the file. For the blocks that come with GoTail, and those you make with a function such as `blocks.RegisterStructBlock`, nothing changes.
- `RenderPublic` is no longer part of `streamfield.Block`. For the HTML of any block, call `streamfield.Render(ctx, block)`.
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
