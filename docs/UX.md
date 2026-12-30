# UX and information architecture

This page owns where things are in the Redgres console and how its workflows behave. [UI_DESIGN_SYSTEM.md](UI_DESIGN_SYSTEM.md) owns how they look and move, [API.md](API.md) owns requests, fields and error codes, and [SECURITY.md](SECURITY.md) owns what the server enforces. [TRACEABILITY.md](TRACEABILITY.md) owns what is implemented and proven.

The user is the owner of one server. The main tasks: see whether everything is reachable, create or change a project database or Redis ACL user, hand its credential to an application, and look at or correct the data that applications stored.

## Navigation and paths

| Group | Page | Path |
|---|---|---|
| – | **Overview** | `/` |
| **PostgreSQL** | **Databases** | `/postgres` |
| | **Activity** | `/postgres/activity` |
| | **Security overview** | `/postgres/security` |
| | **Extensions** | `/postgres/extensions` |
| | **pgAdmin** | `/postgres/pgadmin` |
| **Redis** | **Keys** | `/redis/keys` |
| | **ACL users** | `/redis` |
| | **Permission presets** | `/redis/presets` |
| | **Redis Insight** | `/redis/insight` |
| **Server** | **Live stats** | `/stats` |
| | **Backup and restore** | `/backups` |
| | **Updates and clean-up** | `/updates` |
| | **Logs** | `/logs` |
| | **Audit** | `/audit` |
| | **Terminal** | `/terminal` |
| | **Domain & Network** | `/domain` |
| – | **API and MCP** | `/api-keys`, its reference `/api-keys/reference` |
| – | **Settings** | `/settings` |
| – | **Documentation** | `/docs` |

A dash marks a page that stands alone in the menu. `/setup` is outside the console and in no menu: the link of a new server opens it ([Creating the account](#creating-the-account)).

- Reload, bookmarks, Back and Forward work. An unknown path shows Overview.
- Back and Forward also open again what was open on that page: the database, the ACL user, or the Redis key with its search. Pressing the page in the menu shows its list.
- The path names the page and nothing else. A chosen database, table, key, ACL user, article, search text or credential never enters the URL.
- What Back opens again is kept in the memory of the page only, because the browser writes its history to the disk. No name of a database, user or key stands in the history or in browser storage, and a reload forgets them.
- Sign-out and a password change return the path to `/`.

## Shell

- The sidebar, 1024px and wider, holds the wordmark (opens Overview) and the navigation, and nothing below it. Its ground reaches the end of every page.
- PostgreSQL, Redis and Server hold their pages like the branches of a tree. Pressing the name folds the pages away and brings them back. All three start open, and one opens by itself when one of its pages is opened from anywhere: Overview, Search, Back. Folded around the open page, its name takes the place of that page in the menu and is marked as current. A fold lasts until the next reload and is stored nowhere.
- A green dot at **Terminal** says that a shell is open, and one at **Backup and restore** that a file is on its way to the server. A dot in the color of the text at **Updates and clean-up** says that a newer Redgres is out, and at **Backup and restore** that a file waits for the owner, because it did not arrive completely or was not opened. While the page is folded away, its dot stands at **Server**. A screen reader hears it with the name.
- The title in the browser tab is the group and the page as the menu names them, or the title of the open article.
- Navigation entries are links. Ctrl/Cmd-click or a middle click opens the page in a new tab; a plain click stays in the console.
- The rail, 768 to 1023px, holds icons only and always shows every page. A label appears on hover and on keyboard focus. In a window too low for all icons the rail scrolls, and the labels are left to screen readers.
- The menu begins at the top and ends at the lower edge of the window in all three forms: **API and MCP**, **Settings** and **Documentation** stand there, and the room of a high window is above them. Opening or folding a tree does not move them while there is room.
- Every page stays reachable in a low window: entries and gaps get smaller first, and what still does not fit scrolls, with a fade at the lower edge that is never larger than what is out of sight. For a mouse, the whole menu fits with everything unfolded from 640px of height on, which is a small laptop.
- The drawer, below 768px, opens with **Open menu** and starts on the current page, or on the name of its group while that is folded. It closes on selection, Escape, **Close menu** or a press on the backdrop.
- **Create database** is a plus on the Databases row of the sidebar and the drawer. It is there only while a PostgreSQL page is open.
- The top bar holds **Search**, the health mark, **Help** (opens Documentation), the theme button and the owner menu. Phones leave out Help.
- The theme follows the operating system, also while the page is open, until the owner chooses. The choice is the only thing Redgres keeps in browser storage.

### Health mark

- The words are **Healthy**, **Needs a look**, **No answer** and **Checking**. A number behind **Needs a look** says how many things on Overview it is about.
- It is never green when nobody knows. Without an answer of the server the word is **No answer**, on every page.
- Healthy means that nothing needs the owner: every service, pgAdmin and Redis Insight included, answers or is not set up, and the server has no finding ([ADR-031](decisions/ADR-031-messages-when-something-is-wrong.md)), such as a backup that failed or a disk that is nearly full. What only happened, such as a sign-in from a new address, stands on Overview and leaves the mark green.
- It stands in the top bar on every page, and pressing it asks again and opens Overview, where the services stand. The word stands beside the mark at every width, and each word has a mark of its own shape. A screen reader hears "Health: Healthy. Open Overview", and every change by itself.
- One part of the shell reads the state, and every page shows that same answer. It reads when the console opens, when Overview asks, when Live stats sees a service stop or come back, when the server falls silent or answers again, after every run on Updates and clean-up, and when the window comes back into view after a minute or more.
- Between these it asks by itself, only in a window that is in view: every 5 minutes while all is well, because on most pages nothing else would notice a stop; every 15 seconds while a service does not answer, because one that starts needs seconds; and every minute while something else needs a look, because the server looks that often.
- What it asks by itself does not count as use of the session, and it waits while something typed or a password shown once would be lost.

### Owner menu

- It contains **Change password** and **Sign out**. The version of Redgres stands below the menu, with the newer one when there is one ("Redgres 1.3.0, 1.4.0 is out"). It is not an item of the menu; a screen reader hears it as its description.
- Down opens it at the first item, Up at the last.
- Arrow keys move and wrap; Home and End jump.
- Escape closes it and returns focus to its button. Tab closes it and moves on. A click outside closes it too.

### Skip link and page focus

- **Skip to content** is the first focus stop. It moves focus to the page and leaves the address alone.
- After a page change, focus goes to the page heading, or to the database, ACL user or article a search result opened.

## Search

- Open it with **Search**, `/`, or Ctrl/Cmd+K. The keys do nothing while the owner types in a field or a dialog is open.
- It finds pages, documentation articles and their headings, server commands, project databases and Redis ACL users. Protected ACL users are left out. Rows and Redis keys are searched on their own pages.
- It only opens things. It never runs an action or shows a credential.
- Articles, headings and commands are found by the start of their words, all of which must fit. At most 8 articles, 5 headings and 6 commands show, so that databases and pages stay in sight. A heading opens its article there; a command opens **All commands** at that command.
- An error that an article explains is found as it was copied, with everything before and behind it and with names in quotes inside it. Such a line may be longer than 128 characters. The server is not asked then, because no name is that long.
- Pages and articles are matched in the browser. The server is asked shortly after typing stops, and an older request is cancelled.
- If the server search fails, page and article results stay. If only one service fails, its group says that it did not answer or **Not set up**, and the others stay.
- Arrow keys move through the results; Up from the first returns to the field. Escape, **Close search** or the backdrop closes it.
- Closing clears the text and returns focus to the button that opened it.

## Sign-in and session

- The sign-in page shows no service state, host, version or counts.
- **Username** has the focus when the page opens.
- A wrong user name and a wrong password give the same answer: **Invalid username or password.** The password is then focused and selected.
- With the second step on, the page asks for the code after the right password: **Enter your code**, one field, **Sign in**, and **Start again**. **Phone gone? Use a recovery code** changes the field and the keyboard of the phone. When the clocks of the server and of the computer differ, the refusal says both times, because nobody would find that alone. The fifth wrong code leads back to the password, and the page says that it was the fifth.
- After too many attempts the button is disabled, and one message says what happened and counts down, for example "Too many login attempts. Try again in 1:30 minutes." **Change password** and **Terminal** do the same.
- **Change password** says what is wrong before anything is sent: fewer than 15 characters, or two entries that differ. The button waits until both are right. Its first sentences say what follows: signing in again, the terminal opens with the new password if it is on, and all API keys stop working.
- A password change leads to the sign-in page. When the new password did not reach the terminal, or nobody can tell, that page says so and shows the one command that gives it to the terminal. That stays after a failed sign-in.
- Screen readers hear the countdown at its start and end only.
- **Sign out** closes the console and drops every ticket, dialog and typed value with it, in the other tabs of this browser too: they say "You signed out in another tab." A tab that comes back into view asks whether its session still stands.
- If signing out fails, the console stays open and says **Sign-out failed**. It never claims that the session ended.
- If the session ends on the server, the next request closes the console, clears the same things, and shows **Your session has expired. Sign in again to continue.** If another sign-in or a new password from root ended it, the page says that instead, with the time and the address, and what to do if it was somebody else.
- Changing the password asks for the current one and the new one twice, with at least 15 characters. It ends all sessions, so the owner signs in again.
- A stale CSRF token is refreshed and the request repeated once, without a message.

### Creating the account

- The link that root made opens `/setup`. What stands behind the `#` leaves the address before anything is drawn, and stays in the memory of the page only.
- **Create your account**: the username is filled in with `admin` and can be changed, and the password has the focus. It is typed once, because it can be shown. Both fields are named so that a password manager offers a password and saves it.
- The line below the password says what is still missing while it is typed: "At least 15 characters.", "7 more characters.", "Long enough." It becomes an error only when the form is sent. What the server refuses stands at its field, and nothing has to be typed again.
- While the link is checked the button says **Checking your link**, and typing is possible already. **Create account** opens the console, signed in.
- **This link does not work**: it was used, replaced or is too old; the page cannot know which. It shows the command that makes a new link, and the way to sign in. **This link is not complete**: the part behind the `#` is missing or cut; no request is sent.
- Opening another link in the same tab checks that one.
- When Redgres does not answer, the page says that, with **Try again**, and does not blame the link. After too many attempts it counts down like sign-in and then checks again by itself.
- Somebody who is signed in lands in the console.
- Below the form, after a line with **or**, stands **Restore from a backup file**.
- The sign-in page looks the same with and without an account.

### Restoring everything on a new server

**Restore from a backup file** puts three steps in the place of the form, as in **Domain & Network**: **Upload your backup**, **Restore it on the server**, **Sign in** ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md) points 20 to 22). The first address of a server is not encrypted, so this page never asks for the password of the file. The file is locked on its way. The heading of this page and of the others of the setup link stands at one height, whatever takes the place of the form.

- The first step says that a file can be a download or a copy that Redgres sent to another place. Until a file is chosen it also has the command that loads such a copy on the server itself, and says in which window to run it.
- It sends the file in pieces, with a bar and the numbers beside it. After a lost connection it goes on by itself, and when the server is busy it keeps trying. What ends it stands there with its reason: no room, with both numbers, a name or a file that cannot be one of a backup. **Choose file** is there as soon as the server has said that it can take one, and its place is kept until then. When that takes longer than half a second, the step says that it asks.
- The second step shows the command for the server and waits. It names the key that ends the installer's wait for the account, because the installer may still stand in that window. When the command has the password, the step says what is being restored, with a bar and the same number beside it: "Restoring the databases, 2 of 12." The console starts again meanwhile and can be away for minutes. A calm line says so; it is never an error. Before that the line does not speak of a restore.
- The third step has **Sign in** and says which name and password to use. At an address without encryption it adds that the password should change once the domain works. "Everything is back" stands there only when nothing is missing, and "Everything in the file is back" when only databases are away that were made without Redgres or could not be described. Each database that did not come back is named with its reason, and so are the account and the audit log. Of single things that were left out, such as an event trigger, it says how many, and that Overview has the rest. When the old account did not come along and this server has another one, the page says to use that, with the command that makes a new password for it; when it has none, it has the command that makes a link for one.
- When the restore stops, the page says that the window on the server has the reason, shows the command that starts it once more, and offers another file.
- **Create a new account instead** leads back to the form. When a file or a part of one has arrived, it asks first, and says that what has arrived stays for a day. Choosing another file than the one that is there asks as well, and nothing is sent before the answer. The same backup downloaded a second time is another file with the same name, and the question says so. When the server refuses the other one, the first is still there and the page goes on with it; what it says then is about "the other file".
- The right to go on with a file stays in the memory of the page, like the link. A reload loses it. The page then says that it has forgotten the link and how to go on: open the link again and choose the same file, which goes on where it stopped. When the whole file had arrived, it shows the command for the server instead, because nothing more is needed here. After the end of the restore it leads to **Sign in** and says which account counts. When the old one did not come along, it has the same command as the third step.
- While a backup is being restored, the setup link of another window says that no account can be made until it has ended. It promises no account, because nobody knows yet whether the old one comes along.
- A second window can take the file over: **Go on in this window**. The other one stops and says so.
- A server with only the application, or without the units of the backups, says that in place of the steps.

## Behaviour shared by all pages

### Words for states

| Word | Meaning |
|---|---|
| **Reachable** | The last check got an answer |
| **Unavailable** | It is set up and did not answer, or the answer was not understood |
| **Not set up** | This server is not configured for it |
| **Not connected** | This version of Redgres does not connect to it |
| **Not available** | Redgres could not find out |
| **Saved** / **Not saved** | The vault holds a password for this project user, or does not |

- A failure is never painted as an empty list, a zero, "No" or "Healthy".
- An unavailable dependency affects its own section. The other sections keep their content.
- Messages are the server's own safe texts or fixed ones. Hosts, ports, paths, SQL and raw errors are not shown.
- What could not be loaded is told in one sentence, with what that means: "PostgreSQL did not answer, so the databases cannot be listed." Beside it stands one **Try again**. It takes the message away, shows the page as while loading, and asks again. The focus goes to the part the message was in, and the page does not scroll.
- No other text says "Try again": in a dialog the button that sends is that button, and a page that goes on asking says so.
- Where several parts of a page fail together, one message at the top with one **Try again** stands for all of them, and each part names in one muted line what is missing. This holds for an open database, and **Settings** when its switches are missing.

### Loading and refresh

- The first load shows a skeleton of the page, with every name and label that is already known. The answers fill it without moving it.
- **Refresh** keeps the last answer on screen, dims it, and replaces it when the new one arrives.
- The answer to an earlier selection is cancelled or ignored. It never lands on the current one.

### Times

- All times are UTC, for example "22 Dec 2026, 15:29:07 UTC". The exact stored value is in the tooltip.

### Dialogs

- Escape and **Cancel** close a dialog and return focus to the control that opened it. A click beside it does not close it.
- Errors stay inside the dialog, beside its buttons, and what was typed stays with them.
- The field with the focus is always whole above the buttons, also after an error has made their bar higher. A field gets the focus on opening only if it is in view while the dialog stands at its top; otherwise the first control gets it.
- Closing a dialog in which something was typed about stored data asks **Close without keeping it?**, with **Keep editing** and **Discard**. Back and every other way off the page ask **Leave without keeping it?** first.
- Enter sends a dialog from a field of one line, Ctrl/Cmd+Enter from a field of several. A dialog with such fields shows the keys in its button, and says when a new value ends with an empty line.
- While a request runs, the dialog cannot be closed or sent twice.
- Emptying tables, deleting a database, deleting rows and deleting an ACL user ask for the exact name **and** the owner's Redgres password. Deleting Redis keys lists them and asks for the password.
- A wrong Redgres password clears only that field and puts the focus there. Closing, success, another selection and the end of the session clear both.
- The dialog is not the protection. The server checks the name, the password and every other rule again.

### Opening something from a list

- A list has the full width. Opening an entry puts it in the place of the list, also at full width.
- A strip above it leads back (**All databases**, **All users**) and to the other entries of that list. On wide screens and phones alike. The entries are one Tab stop; arrow keys, Home and End move between them.
- Focus moves to what was opened, and back to its row in the list.

### Changing stored data

Rows and Redis values share one way of working. ADR-015 has the reasons, [API.md](API.md) the limits.

- Everything that changes stored data starts turned off. [Settings](#settings) lists the six permissions: change rows, delete rows, empty tables, delete databases, change Redis values, delete Redis keys.
- A button for something that is turned off asks **Allow changing rows?** or the like, takes the Redgres password, and then goes on with what was asked. **Allow changes** below the data does the same.
- If the server configuration forbids a change, its button is disabled and the page says so. The console cannot turn it on.
- A double click, a second click, Enter, or simply typing on a chosen cell edits it in place. Enter, Tab and a click elsewhere keep the text, Escape drops it.
- What was typed is marked and waits. A bar below the data counts it: "3 changes in 2 rows. Nothing is saved yet.", with **Discard** and **Review and save**. Discarding more than one change asks first.
- The review shows every old value next to its new one, says that Redgres keeps no copy of the old ones, and asks for the Redgres password.
- The bar stays at the bottom of the window and never covers the cell in focus.
- Everything in one review is saved, or nothing is. If a value was refused, the reason stands beside it.
- If somebody else changed the same row or value since it was loaded, nothing is saved. The dialog says so, and **Discard** then loads what is stored now.
- Leaving with changes that are not saved asks **Leave without saving?**, with **Stay** and **Discard and leave**. When several things would be lost, one question names them all. It lies above any open dialog. The browser asks in its own words when the tab is closed or reloaded.
- Adding a row overwrites nothing, so it asks for no password. If the answer is lost, the page says that the row may have been saved.

## Overview

It answers one question: does anything on this server need the owner?

- **Wiring**: one wire for each service leaves Redgres. Solid is reachable, broken is unavailable, dotted is not set up.
- The drawing is hidden from screen readers. The list beside it says the same in words.
- The five services are Redgres state, PostgreSQL direct, PgBouncer, Redis and Tool links. Tool links is pgAdmin and Redis Insight, which the server asks on their loopback address. **Set up** stands there when it cannot ask one, because then nobody knows more.
- If the service state cannot be read, the page says so with **Try again** for all of it, and shows no wiring, no recent audit and no quick create.
- PostgreSQL, PgBouncer and Redis show seven figures each, the version first and the latency last, in the same columns. PostgreSQL and PgBouncer come from one request, Redis from another. If one fails, **Metrics unavailable** and the reason stand in its place, never zeros. The number of databases and their size come from the list of the Databases page, may arrive later than the rest, and say **Unknown** when it fails. When the size of one database is not known, a plus follows the sum of the others: "24.0 MB+". When all connections of PostgreSQL are in use, or it is starting, the line of the service says that instead of "did not answer". From 90% of its memory limit on, a Redis that deletes keys when it is full says so. One that refuses to store more is a finding.
- If Redis has no ACL file, the page warns that users created here are lost when Redis restarts.
- On an address that is not encrypted, one quiet note below the title says so and leads to **Domain & Network**. Over HTTPS and through SSH it is not there.
- **Recent audit** lists the eight newest events. Its failure leaves the rest of the page alone. One quiet line below its heading says when and from where the owner signed in before, and how many sign-ins failed since, and leads to **Audit**. The very first sign-in has none.
- When somebody typed the right password and did not get past the code of the second step, a warning below the title says so, with the way to **Change password**.
- **Quick create** offers **Create database** only while PostgreSQL direct is reachable. Until that is known its place stays empty.
- **What needs the owner** is a list below the title, and only when there is something: the heading **Needs a look**, or **Good to know** when nothing is wrong, and for each finding one sentence, for how long (of sign-ins when the last one was, and nothing for what else is only good to know), and the page that helps, by its name in the menu. The most important comes first, and each level has a mark of its own shape. They are the sentences of the messages. About locks there is one more, with the database and the user that hold the most, because a message names neither. A service that runs and refuses is not called one that does not answer, and its link leads to Activity or Logs and not to a restart. The mark in the top bar counts the same list. That somebody typed the right password stands there only while the warning at the top does not say it already. About backups the server says what is overdue: a chosen moment is 12 hours or more ago, or 6 with more than two a day, and there is no backup since. With one every day that is the case after 36 hours, and on a new server 12 hours after its first moment. Automatic backups that are off are a choice of the owner, so Overview says nothing about them. That no backup has left the server for a week, and that databases made by hand are not in the file for a new server, is **Good to know** and no fault, so the mark does not count it.
- After everything of another server came here from a file, one panel says **Restored from the backup of today, 02:41 UTC**: which databases did not come back, each with its reason and, for a day, the command that adds those that still can; the account or the audit log of the old server when they did not come along, and why; which databases have a new password; what did not come back with them, and why; and what only the owner can do, with the ways there: applications, the files they keep on the old server and what else stays behind, domain, other computers, API keys, the second step at sign-in, the alerts, and the copies and times of the backups. A reason leads to what helps, as on Backups. On an address that is not encrypted the step of the domain says to change the password afterwards. It is about all restores from that file together: adding one database, a try that failed, or any other restore takes nothing from it, and a database that is there by now is no longer called missing. **Done** closes it on this browser. After 30 days it goes by itself. The panel and the list stand there from the first moment when Overview is opened again, so nothing moves down.
- **This server** is one line below the services: processor, memory, the fullest disk, how many updates wait, and the way to **Live stats**. Its place is there from the start. What cannot be read is left out without a message, because the page behind the link says why.
- **Refresh** reads the services, their figures, the server and the recent audit again.

## Databases

### List and open database

- The list shows each project database with its user, size and open connections. System, state and other protected databases do not appear.
- A database that is closed to Redgres says **Size unknown**. It takes nothing away from the others.
- A database whose user was made by hand says **Made by hand** in the list. Its page begins with what does not work with it, why, and the one command that hands the user over, with **Check again**, which reads the list again as well. A user with rights of an administrator gets no command: the page leads to the article about giving the database a user of its own. **Rotate**, **Duplicate** and **Restore** are not offered until then; deleting and emptying are closed and say why.
- The line below the title says how many connections the user holds and may hold: "7 of 20 connections in use". When all are in use, a sentence says so and offers **Change the limit**. **Change** beside **Connections at most** in the settings of the database opens the same dialog: 2 to 500, or **No limit**, without a password.
- An open database is one page, read from top to bottom: its URLs, its tables and the rows of the chosen table. **Settings, extensions and data removal** stands closed above the tables, so that a long table never pushes it out of reach.
- Details, connection URLs and tables load separately, and each can fail alone.
- Choosing another database, leaving the page, sign-out and session expiry clear the ticket, dialogs, rows, row search and row selection.
- A cut-off list says so: 500 databases, 500 tables.
- With hundreds of databases the list does not wait for their sizes. A database that is not measured yet says **Measuring**, and the size comes a moment later without a press.

### Connection URLs

- **Direct URL** is for migrations and long sessions, **Pooled URL** for the many short requests of a web app. The pooled one is missing only without PgBouncer.
- A URL works from where the page says it does. While access from other computers is closed, one sentence says that the URLs work for programs on this server only, and leads to the section that opens it. Once it is open there is nothing to say, and nothing is said.
- The password in the URL on screen is masked.
- **Copy** fetches the real URL and puts it in the clipboard without showing it. The button then says **Copied**, until something else on the card is copied. One sentence below the URLs says that a copied URL contains the real password.
- If the browser refuses the clipboard, a credential ticket opens so that the owner can copy there.
- One small choice below the URLs says for which program they are written: **Most programs**, **Node.js with pg** (this package takes `sslmode=require` for a full check), **Go with lib/pq**, or **PHP, Laravel**. It changes the URL on screen, what Copy copies, and the ticket. It is kept while the page is open and nowhere else.
- The last two lose rows through the pooled URL without one more setting, and no error says so. So before anything is chosen, one sentence names them, and Gitea and Grafana as well, because their owners need not know what these are written in. The URL for Go has its setting (`binary_parameters=yes`). That of PHP is the same as for most programs, so the line for Laravel stands below it to copy, one that fits every version of PHP. Without PgBouncer both choices are missing, and the sentence too.
- A link behind each choice leads to its place in the article.
- A program in a container needs another address. One link below the URLs says so and leads to the article.
- Copy and **Reveal** need a saved credential. Without one there are no URLs: the page says that Redgres has no saved password, and that **Rotate** makes one if the project user may be rotated.

### Create

- **Create database** asks for **Database name** and **Project user**. The user name is suggested as `app_` plus the database name until the owner edits it.
- Names are checked while typing. There is no password field: Redgres generates the password and saves it in the vault.
- Success opens a ticket. Dismissing it opens the new database.
- Create is closed while a ticket is open, while another change runs, and when the list could not be read.

### Reveal and rotate

- **Reveal** opens a ticket with the saved password. It changes nothing.
- Reveal and **Copy** check the saved password with PostgreSQL first. When PostgreSQL refuses it, there is no ticket and nothing is copied: the page says that it is no longer the password PostgreSQL has, and **Rotate now** beside the sentence opens the dialog that makes a new one. On a phone the page scrolls to that sentence. The button is missing where a new password does not help: for a database that was made by hand, and for a user past the end date that somebody set in PostgreSQL. **Rotate** refuses such a user with the same sentence. When the check was not possible, the ticket or the page says so.
- **Rotate** asks for the database name, then **Rotate now**. The ticket warns that the previous password stops working and that every application must be updated.
- The password and its saved copy change together or not at all. A failure closes the dialog, and the page says that nothing was changed, or why it may have changed or did change: PostgreSQL or Redgres itself did not answer, or the audit log could not be written, and then the new password is not shown. **Reveal** has the one that works.
- Rotate changes the password and nothing else. The connection limit stays.
- **Rotate** and **Duplicate** show only when the project user can log in, is not a superuser and was not made by hand.

### Duplicate

- **Duplicate** asks for a **New database name** and a **Project user**. It warns first that open connections to the source are closed, with their number, and that applications cannot use the source until the copy is complete. When the source is still in use and stops the copy, the message says that and names what it can be: an application that came back, a backup, or somebody in psql or pgAdmin.
- The copy runs on the server. The page shows "Duplicating database." with the operation ID and follows it.
- Creating, everything about passwords, emptying and deleting are closed meanwhile.
- Success opens the new database. No ticket opens; **Reveal** shows the password.
- Leaving the page or choosing another database stops the display, not the copy.

### Tables and rows

- **Tables** is an index in columns: each name with its estimated number of rows, or a dash if PostgreSQL knows none. From 13 names it can be filtered; a long one starts with 60 and **Show … more**.
- Tables of another user are in the index with the name of that user. One that the user of the database may not read cannot be opened. A sentence says how many there are, that the application cannot use them, and leads to the command that repairs it. An empty database with nothing hidden leads to the article about bringing a database from another server.
- Choosing a table opens its rows below the index. The index stays, and the table's own name is a menu that leads to the other tables.
- Rows come 50 at a time, or 25, 100 or 200, with the range and the total. A total that was not counted to the end reads "about".
- **Refresh rows** reads the page of rows again and keeps what was typed.
- **Search rows** finds rows where the chosen column, or any column, contains the text, up to 128 characters. It runs on **Search**, not while typing.
- A column heading sorts by that column: up, down, then not at all.
- NULL is shown as **NULL**, so it differs from an empty text. "This table has no rows." shows only after a successful answer.
- The grid is one Tab stop. Arrow keys, Home, End, Page Up and Page Down move between cells, Ctrl/Cmd+C copies the value of the cell.
- **Open row**, at the start of a row, shows every column with its whole value and a field for each. A value over 256 KB shows its start only and cannot be changed.
- **Add row** offers every column that can be filled. An empty field says what the column then gets: its default, NULL, or that it needs a value.
- Ticked rows bring **Delete … rows**. The dialog names the rows and asks for the table name and the Redgres password.
- **Empty table** removes every row of this one table, also when a search shows fewer or none, and says so.
- Columns that PostgreSQL fills itself can be read, not changed.
- Rows are read and changed as the database's own project user, never as the administrator. If its saved password no longer works, the page says so and asks to rotate it.

### Empty and delete

- Tables are **emptied**, and databases, rows, users and keys are **deleted**, in every button, title and article. The word of SQL stands once, in the explanation of the dialog: "This is TRUNCATE in PostgreSQL." The audit log shows the same words beside the stored name of the action.
- The title of a dialog that asks for a confirmation is a question.
- **Empty tables** empties every project table and restarts the sequences they own. Tables and structure stay.
- **Delete database** closes open connections and deletes the database. The project user is removed too, unless it owns another database.
- Deleting needs a backup from the last 24 hours that passed its restore test, and a copy of it outside this server. A download counts, and so does a copy that Redgres sent. The page says so.
- The server enforces it, and also wants a passed restore test of that backup. A refusal appears in the dialog with the reason. That nobody tested the backup is another sentence than that it failed. **Copy now** is named only when it sends the backup that is asked for: with several a day the newest one is often without a test, and then only the download helps.
- It can fail after the database is already gone. The list is then read again.
- Both are off until the owner allows them, as described under [Changing stored data](#changing-stored-data).

## Security overview

It answers who can reach each database, and which project users can do more than they need. It is read only.

- One line above the numbers says whether other computers may connect at all: **Closed**, **Open to 3 addresses**, or **Open to every address** with the mark of a risk. **Change in Settings** leads to where that is changed. A PostgreSQL that Redgres did not install has no such setting, so there the line leads to the documentation at **Open it by hand**.
- While a change of access restarts PostgreSQL, the page waits for it instead of calling it unavailable.
- If the vault did not answer, the count of missing entries reads **Not available**.
- The PostgreSQL user of a database is called **User** here, as in Databases and Activity. "Owner" is the person who signs in to the console.
- **User privileges** is one column. It names **Log in**, **Superuser**, **Create databases**, **Create roles** and **Replicate**, whichever apply.
- For a superuser it names only Log in and Superuser, because superuser includes the rest.
- Protected databases carry a lock, and the badge **Protected** on phones. They are never marked as a risk.
- A risk mark points at public connect access, or a privileged user, on a project database.
- **Rotation eligible** only informs. The action is in the database details.
- **Open connections** counts all, also the idle ones. They are grouped by database, user, client address, application and state. SQL text is not shown; the page **Activity** has it.
- An address that PostgreSQL does not show to Redgres stands there as `(hidden)`, never as `local`. A line above the groups says so and leads to the way to change it.
- An address is never cut and breaks only after a colon. The connection groups fit every width; the databases scroll sideways on tablets, with their names in view.
- Nothing moves when the two answers arrive. On phones the state of access and the way to change it have a line each for that reason.

## Extensions

It answers what can be added to PostgreSQL, what is there already, and in which project databases each extension is on. Path `/postgres/extensions`, [ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md).

- The sentence below the title says how many are on in the project databases, and how long ago Redgres looked for packages. **Look again** needs no password. When nobody has looked yet, the button says **Look now** and is the main one of the page, because nothing can be installed before that. Without a project database it says **Create a database** first, which leads there, and no row repeats it.
- The list is fixed, in groups by what the extensions are for. Each row has its name, its name in SQL where that is another one, one sentence on what it is for, one sentence on how it stands here, and at most one button. A second one is there only for databases that have an older version.

| How it stands | What the row offers |
|---|---|
| Not installed. The row says which version comes, for which PostgreSQL, how many packages it takes and how large they are | **Install** |
| Installed, or part of PostgreSQL. The row says where it is on and names the version | **Databases** opens the list of the project databases below the row |
| Databases have an older version than the one that is installed. The row says which one, or how many | **Update to** the new version, or **Update in all databases** |
| PostgreSQL has to load it at its start | **Restart PostgreSQL**, with a box to check that open connections break |
| Installing it would also change packages that are here, mostly PostgreSQL itself | **Open updates** |
| The package sources of this server do not offer it, or `shared_preload_libraries` was set by hand | A link to the passage of the documentation that helps |

- **The version stands in the same sentence as the databases**, and answers whether it is the newest and fits: "Version 1.0.0, the newest for PostgreSQL 19." That is said only after a look at the package sources, and always of what comes with PostgreSQL. Before one it says "made for PostgreSQL 19". A newer package that waits is named, with the way to the updates, and so is that one is held back.
- In the list of databases each line says whether it is on, with its version, and has **Turn on** or **Turn off**. A database with an older version than the one that is installed also has **Update to** the new one. When the list is open, a single one has its button only there. One with a newer version gets words and no button, because nothing leads back.
- The window of an update says from which version to which, that the data stays, and that nothing changes when something is in the way. It recommends a backup from the last day for extensions with kinds of values of their own, with the way there, and to restart the application afterwards for those that are packages of their own, with PgBouncer when it uses port 6432 and the way to where that is done. Several databases are counted while it runs. When it worked in some of them, the panel says in how many, and names every other one by reason, however many they are.
- Every action asks in a dialog that says what happens, and takes the Redgres password. While one runs, the other buttons wait.
- **What was started here is told in the row it was started in**, between its head and its databases. The page does not scroll, only what is below the panel makes room, and the focus goes back to the button that was pressed, or to the one that took its place.
  - An installation and a restart show the step, the time, and the output on demand. Turning on or off takes one line.
  - What worked leaves one quiet sentence, together with the changed line, until the next action. After an installation the list of databases opens by itself, because choosing them comes next.
  - A failure says why, that nothing was changed when that is so, when it was, and what to do next. **Show the output** has what the server printed. When the way on is in the documentation, the link leads to the passage about that reason.
  - In a long list of databases the panel stays below the top bar as long as there is something to read. It never covers the button that has the focus. In a window below 600 px it is short, and the rest of its text scrolls.
  - When it worked and the new list did not come, the sentence says that what is shown is from before.
- With more than ten databases, **Close this list** stands at the lower edge of the window as long as the list is in view. It leads back to the row.
- What was started elsewhere (in another tab, before a reload, on another page) stands at the top, as on Updates and clean-up. Nothing is told in both places.
- A database that did not answer says so in its line, and the sentences above count only those that did. With more databases than the list holds, its last line says how many it shows.
- When PostgreSQL does not answer, no row claims anything about it. When only a refresh failed, the last answer stays with a warning that it may be out of date.
- Extensions that somebody added by hand stand at the end, below each other by database. The page shows them and never changes them.
- After the list, **How to add it by hand** is for whoever did not find an extension there.
- Where the helper is missing, the page has the command that adds it. A PostgreSQL that the installer did not set up gets the list without buttons.
- An open database names its extensions under **Settings, extensions and data removal**, and leads here.
- Nothing moves when the first answer arrives.

## Activity

It answers: everything is slow, who is to blame, and how do I stop it? Path `/postgres/activity`, [ADR-035](decisions/ADR-035-what-postgresql-does-now.md).

- The sentence below the title says how things stand: who keeps others waiting comes before who holds many locks, then what was left open, then what only takes long.
- **Right now** has one list. Whoever keeps others waiting stands first, with those that wait for it below, on a line that leads down from it. Then come those that hold many locks, once half of the room for them is taken: "Holds 9,214 locks", the most first. Then transactions that were left open for more than a minute, then queries that run for longer than a second, the longest first. The first line of each row says in words what is the matter. Below it are the database, the user, the program, the address and the process ID, and the start of the query, up to 600 characters, in which text in quotes is left out. One line below the list says why.
- **Cancel query** and **End connection** stand only at the connections of projects. At all others stands what they are instead: "PostgreSQL tidies up", "An administrator", "Redgres itself". A program whose user was made by hand says so, with **What to do**. A transaction in which nothing runs has no query to cancel, and neither has one whose query began less than a second ago.
- Each asks in a dialog that says what the program gets and what is undone, with the database, the user, the query, the time that its row says, and that of the whole transaction when it is longer. It takes no password. What became of it stands above the list, and the heading of the list has the focus. When it was over by itself in the meantime, the page says so, also whether the connection goes on, and stopped nothing.
- The page asks every three seconds, and only while its tab is shown. **Live** pauses it, as on Live stats. What is over stays for one more look and says "Has ended". While the pointer or the keyboard is in the list, nothing in it moves: new rows come below, and what is over keeps its place. A job that runs one query after the other in one transaction stays one row, and so does a procedure that saves after each part.
- A long list starts with twelve rows, and with three of those that wait for the same connection. Whoever keeps others waiting is always there, also below the twelve.
- **Connections** says how many are in use of those that websites can get, and how many of the kept ones, with a table for each database. From 90% on, a warning at the top leads to what to do, and so does one from 75% of the room for locks on.
- **Queries that took the most time** counts since the counters began, which it says. Without `pg_stat_statements` one sentence leads to the page **Extensions**.
- **Largest tables** are those of all project databases. A database that could not be measured is named. A table in which deleted rows pile up says so and leads to the documentation.
- The last two are read when the page opens and with **Look again**, because they cost PostgreSQL more.
- When PostgreSQL has no connection left, no room for locks or is away, the page says which of these, keeps what it had with the time it is from, and goes on asking.
- Without the right to see all sessions the page works for those of the projects, and leads to the passage about it.

An open database shows the size of each table beside its rows.

## Redis keys

It answers what the applications store in Redis, and lets the owner correct it.

- Names are grouped at their colons. **Groups** is the same index as the tables of a database: `storefront:` with its number of keys, then `storefront:session:` inside it. A path above it leads back to **All keys**. Its steps are links on the way up, each its own Tab stop.
- While Redis holds no keys, the page says how they get there, and **Create an ACL user** leads to where that is done.
- In a large Redis the groups are counted from a part of the keys. The page says of how many.
- The keys of the chosen group stand below: name, type, what they hold, memory, expiry and the start of the value. They are in the order of their names. With more than 20,000 keys in Redis, very long names or a slow Redis they come in the order in which Redis finds them. Keys that are replaced all the time do not stop **Load more**.
- The columns have the same width whatever the names are. A long name is cut in the list, and whole in its title and in the opened key.
- **Search keys** finds keys whose name contains the text, within the chosen group. It can be limited to one type. A search through many keys can come back short; **Load more** or **Keep searching** goes on.
- Opening a key shows its value in the place of the list: a text, or a grid of its fields, items, members or entries. The path above leads back to its group.
- Texts, fields, list items and scores can be changed. Fields and members can be added and removed; stream entries can only be removed.
- **Change expiry** sets a time or **Never expires**. It starts from what applies now, and asks for the Redgres password.
- **Delete key**, or **Delete … keys** for ticked ones, names every key, says that it cannot be undone, and asks for the Redgres password.
- A value that is not plain text, or that is too long to load whole, can be read and not changed. The page says which it is.
- Values of a type Redgres does not know are not shown. The page points at Redis Insight.
- Keys and values are never written to the audit or a log.

## Redis ACL users

### List and open user

- The list shows each user's preset, key prefix and states: **Disabled**, **Protected**, **Limited**.
- It has 500 users at once, and **Load more** below it adds the next ones; the line beside it says how many of how many are shown. From 21 users on a search stands above it. It asks the server, so it also finds a user that is not on the page yet. When the next users do not come, those that are there stay.
- The strip above an open user names the 50 before and after it, as on the page of the databases.
- Not set up, no answer, a refused password and a refused right have their own messages. None of them looks like an empty list.
- An open user shows whether it is enabled, what its key prefix reaches in words, how many keys it has stored and about how much memory they take, and its commands and categories. More than 40 commands stand behind **Show all commands**. **Show these keys** opens the Keys page at that prefix.
- **Stored** says "at least" when two seconds were not enough to see every key, and that the memory is that of the keys it counted. It names databases other than 0, which the page Keys does not show.
- Its connection URL stands right below the name and the actions, above its rules ([Connection URL](#connection-url)).
- **Limited** means that Redgres cannot model the user's rules exactly. Saving new permissions replaces all of them.
- **Rules added by hand** names every rule that Redgres would not have made. It stands there only when there are some.
- Protected users can be read, not changed. The page says why.
- Password hashes and raw ACL rules are never shown.

### Connection URL

It answers how a program connects as this user. The reasons are in [ADR-023](decisions/ADR-023-saved-redis-passwords.md).

- One row, **URL**, with stars for the password. When Redis is on the network for containers ([ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md)) there are two, **Programs on this server** and **Containers on this server**, with one address each. Below them **Connect a container** opens the two commands for a network that only this application and Redis are on, the lines for its Compose file, and the command that joins a container that runs, all with the name of the user filled in.
- **Copy** fetches the real URL and puts it in the clipboard without showing it. The button then says **Copied**. If the browser refuses the clipboard, the credential ticket opens so that the owner can copy there.
- Below it: "The copied URL contains the real password." A URL that works on this server only says so and leads to the documentation about SSH tunnels, because the port of Redis stays closed.
- For a disabled user the row says that Redis refuses the URL until the user is enabled, and nothing says that it works.
- While the connection loads, its place and **Reveal** are there already, so nothing below moves and **Rotate** stays where it is. Without a saved password **Reveal** goes away then, and on a phone the buttons close up.
- **Reveal**, in the row of actions, opens the ticket with the URL, the user name and the password, below the name as on the database page. It changes nothing. Closing the ticket brings the focus back to what opened it.
- Copy and Reveal need a saved password. Without one the row has no **Copy**, there is no **Reveal**, and the page says why. Redgres has no password for this user that works: it was made with 1.3 or earlier, or its password was changed elsewhere. **Rotate** makes a new one and saves it, and the old one stops working. Or the vault cannot be reached now, with **Try again**. Or this installation has no vault; then Rotate shows the new password once.
- Whether the saved password still works is known only when it is fetched. When Redis no longer takes it, it is not shown, and the page says from then on that there is none, and the focus goes to **Rotate** in that sentence.
- If only the connection could not be loaded, **Try again** loads only that. The rules and the actions stay.
- A protected user has neither the row nor the button.

### Presets and custom permissions

- **Permission presets** lists the named sets and their commands. It is read only. A list of more than 40 commands stands behind **Show all commands**, there and on the page of a user.
- **App with cache and jobs** comes first and is chosen when a user is made. Each other preset says what it is not for, so that nobody gives an application with a job library the preset for a cache.
- **Custom** offers the commands Redgres has tested in groups with a name and a sentence each, such as "Scripts". A group is ticked as a whole or opened for its single commands; its line says how many of them are chosen. There is no free-text rule field.
- If these lists cannot be read, the page says so.

### Create and edit

- **Create ACL user** asks for a user name, a key prefix (suggested from the name) and a permission preset. The queue preset also asks for a queue type.
- It is closed while a credential ticket is open, so a password that is shown only once cannot be replaced.
- Success opens a ticket. Dismissing it opens the new user.
- **Edit permissions** starts from the user's current settings and leaves the password alone. Rules that somebody added by hand are named at its top, and they go only with the tick **Take these rules away**; without it nothing is saved.

### Enable, disable, rotate, delete

- **Disable** and **Enable** act at once, without a dialog. Disable also ends the open connections, and the page says how many.
- **Rotate** asks for the typed user name. It opens a ticket with the new password, which is saved, and the old one stops working. A program that is connected keeps its connection, unless **Also end its open connections** is ticked.
- **Delete** asks for the user name and the Redgres password. Open connections end; the user's keys stay in Redis.

### Refused lately

- It answers why a program of this user fails: which command, key or channel Redis refused, how often and when last, newest first, 20 at most. Without a refusal the section says so in one line.
- A command on the tested list has **Allow**, which opens **Edit permissions** with it ticked. For one that stays refused the line says why, and for a key or channel outside the prefix it leads to the documentation about the prefix of each library. A pattern of channels that begins with the prefix is refused because it does not stand in the rules of the user: the line says that, and never that the prefix is missing.
- What the present rules allow by now is not shown.
- Of a key only the start of its name is shown, never the whole name and never a value.

### Delete its keys

- At the end of the page, for a user with one prefix. When the switch **Delete Redis keys** is off, the button asks for it first, as on the page Keys. When the server does not allow deleting, the button is off and the line says so.
- The dialog shows the prefix, how many keys it holds and who else uses them, and asks for the prefix and the Redgres password. Afterwards the page says how many keys are gone, and also when some are left because the time was over.

### Changes that Redis did not save

- Redis without an ACL file forgets changes when it restarts. The change still took effect, so this is a warning and not an error.
- "Redis has no ACL file, so this change is lost when Redis restarts." shows with the user it belongs to. After a delete it shows above the list.

## Credential tickets

A ticket shows a real password. It opens after a create, a reveal or a rotation.

When the password was typed more than 30 minutes ago, **Type your password again** opens first, for a reveal, a rotation and copying a URL with its password. After the right one the action goes on by itself. Creating something does not ask.

- The heading, **Connect as** and the project user or Redis user, says what the ticket is for, and the text below says that the password can be **shown again**: "Redgres can show this password again from the encrypted vault." The same holds for the pgAdmin login.
- Only when the password of a Redis user could not be saved, because there is no vault or it did not answer, the heading says that it is **shown once**, and the text that it has to be copied now.
- The connection URLs come first, because one of them is all an application needs. Username and password follow, for programs that ask for them one by one.
- URLs that work on this server only say so below them. PostgreSQL leads to **Settings**, where access can be opened; Redis leads to the documentation about SSH tunnels, because its port stays closed.
- Each value has its own **Copy**. If the browser blocks it, the ticket asks the owner to select the text and copy it.
- Nothing is copied, downloaded or sent on its own.
- The credential lives only in the memory of the open page. It never enters browser storage, the URL, search, the audit or any log, and the response is `no-store`.
- **Done** (**I have copied it** for a password that is shown only once), another selection, leaving the page, sign-out and session expiry remove it.
- The system clipboard is outside Redgres. The ticket says that what is copied stays there.

### Before leaving a one-time password

- It concerns the password of a Redis user that could not be saved. While it is open and not copied, leaving asks: **This password is shown only once. Leave without copying it?**
- **Stay** has the focus, and Escape means stay. **Leave** goes on and drops the password.
- It is asked for another page, Back and Forward, another ACL user, **Change password** and **Sign out**. For closing or reloading the tab, the browser asks in its own words.
- It is not asked once the password, or a URL that contains it, was copied.
- It is not asked for any other ticket, because those passwords can be revealed again.
- It is not asked when the session expires. The console closes at once.
- `/` and Ctrl/Cmd+K do nothing while a one-time password is open.

## Audit

- Newest first, 50 events per page: when, actor, action, target, outcome, source address and request ID.
- The action is shown in plain words with its stored name.
- **Newest**, **Newer** and **Older** move between pages. There is no total, and none is guessed.
- **Refresh** returns to the newest events.
- **Copy request ID** copies the full ID, which also appears in the server log.
- An empty value reads "Not recorded". It is never filled in.
- Stored text is cleaned of control characters before it is painted.
- The source address is that of the browser or the program (`CF-Connecting-IP` behind the tunnel), and 127.0.0.1 through SSH. The page says so. An actor `key NAME` reads as API key NAME.
- Below the list the page says that old entries are deleted, and leads to how long they stay in **Settings**.

## Backup and restore

It answers whether there is a backup, whether it can be restored, and whether there is one outside this server, and it is the place to bring something back. Path `/backups`, [ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md), [ADR-027](decisions/ADR-027-the-owner-chooses-when-backups-run.md) and [ADR-034](decisions/ADR-034-what-one-failure-costs-and-several-backups-a-day.md); `/system`, the address of the page before it, leads here.

- **Back up now** needs no password and asks nothing. During the pause after a backup the button stays usable and says when the next one can begin. Only when the disk has no room for one more, it asks first: the window names the backups of the last two days that would go, with their times, and wants the Redgres password. When only the restore test lacks the room, the owner can also delete nothing and skip the test.
- **A backup that lacks something says it wherever it is seen**, with the reason: "The last backup is without Redis: it did not run or did not answer. All else is saved." In the list, in the fact **Last backup**, in the window of the download, in the file and on Overview. The sentence that everything is saved is not there then.
- **Saved, but not tested** is a state of its own and no failure. "Not enough room for the test" stands there as a reason. That another one of the day has the test is none, because the owner chose it so: with several a day the fact **Restore test** speaks of the one that was tested.
- **Databases that somebody made without Redgres** are named above the list, in the window of the download and, when nothing worse is there, in the line on Overview: they are not in the file for a new server. Beside them is the way to the article that hands them over ("A database that was made by hand").
- Four facts stand below the title: **Last backup**, **Restore test**, **Copy outside this server** and **Automatic backups**. The third one counts a download, a copy that Redgres sent and one by the owner's own command, whichever is newest, and offers **Download the newest** when that is more than seven days ago or never, or when that backup did not pass its test. When the newest is not good and an older one is, the offer is **Download the last good one**. A backup without one of the databases names it here and has the mark of an old one, and so has one of more than seven days where no other comes by itself. The sentence below the title claims that everything is saved only as long as that is true.
- **Automatic backups** says when they run, such as "Every day at 02:30", "Monday to Friday at 02:30" or "Mon, Wed, Fri at 14:00", when the next one is, and has **Change**. That is in UTC, like every time of the console; on a server with another clock its own time comes first, because the choice above says that one, and UTC stands behind it: "tomorrow, 02:30 (01:30 UTC)". When they are off it says **Off** with the mark of something to look at, that there is a backup only when the owner chooses **Back up now**, and has **Turn on**. When the timer was turned off on the server, it says **Stopped on the server** and has the command that turns it on, because the console cannot. Without the helper for backups it says **Not running**, and also when only the timer is missing on the server. A warning above then has the command that installs it again, and **Back up now** still works.
- **Copies away from this server** ([ADR-030](decisions/ADR-030-copies-away-from-the-server.md)) has two sentences and **Set up** until there is a place. Then it says when the last copy arrived and how large it was, the place, how long copies stay there and which backups go, with **Copy now**. While one is on its way, a bar shows how much of it. When the last one did not work, a warning says so, why in words that help, and when the next try is; the last good one stays named. Setting up has two steps: the place with **Test**, and then the password of the copies, typed twice, with a box that the owner has saved it elsewhere, because without it every copy is worthless. The first step names the databases that are not in the copies because somebody made them without Redgres. The question about the key of an SFTP server has the command that shows the same key on that server. A key that may not delete is taken too, and then nothing is deleted. Secrets are typed and never shown again: an empty field means the one from before, as long as the place is the same. When it is not, the fields say that the key has to be typed once more.
- **Overview** has a line about copies only when they have failed for 45 minutes, or when the newest one outside of the server is too old: a week, or a day more than the longest gap between two backups.
- Every sentence about the next backup follows this choice. Nothing on the page says "every night" to somebody who chose Sundays, or promises a backup when automatic ones are off.
- One warning shows at a time, the most serious one, with the way to what helps: the last backup failed, a database is missing in it, a backup is overdue, its restore test failed, the next one may not fit on the disk, PostgreSQL does not answer or is too old to restore safely. While PostgreSQL does not answer the page asks every ten seconds.
- **What runs** stands at the top: what it is, the step in words, how many databases of how many, and a stopwatch for the eyes. A bar is there only for a file, because nobody can count the rest. A screen reader hears each new step and not the seconds. The page takes over a run before the server speaks of it, goes on after a reload, a restart of the service and a new sign-in, and says since when a silent server has not answered. **Stop** is there only while the server can stop it, and the step then reads "Stopping.".
- How it ended is news for ten minutes, also after a reload, and names what it was about. A failure says what that means for the data first, then the reason, then the way to what helps.
- What did not come back stands there by name, also after an exchange, one sentence for each reason: it needs an administrator of PostgreSQL, it is about another user, Redgres gives no such rules, or it is too long. Three names show, and the rest when asked. **How to add it** leads to the article with the commands.
- A kept database that could not be deleted is named, with what holds it and the way to end that.
- When a button goes away because its run ended, the focus goes to the panel that stands in its place, or else to the page.
- After a restore or a download was asked for, the page goes to its top, where what was started stands, also when the button was far below.
- **Kept from a restore** lists what a restore left behind: the database or the Redis data from before, with **Undo**, or a copy that no application uses, with **Open it** and **Put it in place**. **Delete** asks for the name and the password, and on phones it stands apart at the right edge as in the list of backups. Nothing here is deleted by itself.
- **On this server** lists every backup, the newest first, and one with a date that has not come yet among the last: when and by whom it was made, what it contains, its size, and its restore test in words. **Restore**, **Download** and **Delete** stand in every row at the same place, and one that is not possible leaves its place empty: the newest backup that passed its test has no **Delete**, and the line below the list says why. **Delete** has the colour of danger. On phones they look like buttons, and **Delete** stands apart at the right edge. Of a long list the newest ten show, with every one that came from a file, and **Show all 40** opens the rest. Below the list stands how much room they take, how many days with a backup are kept, and what is not in a backup.
- A question before an exchange says from when the data is that comes into use, that what was written since is then only in the present database, and the name under which that one is kept.
- **Deleted databases** lists what can come back, and until when.
- While something runs, only the buttons that would have to wait for it are off. A question for a restore can be sent while a backup runs: it begins after it, and the window offers to stop the backup instead.
- Without the databases on this server the page says that, and has no button. Where backups are not set up or their helper is missing, it has the command that repairs it; what is there can still be downloaded.

### When backups run

- **Change** and **Turn on** open one window, **Automatic backups**, with the choice in force; **Turn on** has "on" chosen already.
- It asks for on or off, the days of the week, the time in half hours, how often on such a day, and for how many days backups are kept. With several a day the time is called **Counted from**, the window lists the times of the day, says that the full test runs once, and how much room two days of them take. The time is that of the server. When the browser has another time zone, the window says what it is for the owner, and names the day before or after when it falls on one.
- Without a day the button waits, and the reason stands there.
- When they are turned off, the days and the time stay where they are and cannot be used, so that nothing moves, and one sentence says that nothing is backed up by itself and that what is there stays. With fewer days to keep than now, one sentence in the colour of a warning says that older backups are deleted with the next one.
- The Redgres password comes last, for every change, and the button says **Save**, **Turn on** or **Turn off**.

### Restore

- The window asks **What** and **From** in two lists. Nothing is chosen for the owner, unless a database was pressed. Another backup stands in when the chosen one does not have the database, and gives way again for a database that it has.
- What a file says about itself nobody has checked. A backup from a file is chosen by itself only when this server made none with the database, both lists name it as one from a file, and a sentence says to restore it only when the owner knows who made it. Its restore test reads "Passed, says the file" and has no green mark.
- **Beside the present database** comes first and is chosen. It makes a copy, and the window says its name. **In place of the present database** says for how long the application is away, what was written since the backup, and the name under which the present database is kept. A database that is not here has no choice: it gets its name, its user and its password back. The list says whether it was deleted or comes from another server.
- Redis is restored as a whole, and the window says that this is every key of every project.
- Where present data goes out of use, one line says what to do after a break-in: take a backup from before that day.
- What the server would refuse stands in place of the password: no room, with both numbers; a failed restore test; a PostgreSQL that is too old or does not answer; a backup from a newer major version of PostgreSQL, with both versions and the way to the article about moving; three earlier states of the database, or of Redis, kept already. For a database without any backup the window says why: it is new, it could not be saved, or it was made without Redgres. A backup that was never tested can be restored, and the window says so.

### Download and upload

- **Download** says what is in the file, what its restore test said against it, and what is not in it, by name where a database could not be saved or was made outside Redgres. It asks for a password for the file, with a button that shows it, and then for the Redgres password. Redgres keeps neither.
- The browser saves the file. That it arrived is said only when the server says so. Signing out ends a download that runs; a download that was cut off starts again from the beginning. The page knows its download also after the owner looked at another one, and meanwhile offers no second, which would end the first. When the server has seen no beginning after two minutes, the page says so, and the owner can start it again. Only then does the window say that the download that runs now ends.
- **Upload a backup** sends a backup file in pieces and goes on by itself after a lost connection, and when the server is only busy. The page shows the name of the file, a bar and the amounts, as on the first page of a new server, and the same while the server checks the file. What ends it stands on the page with its reason and the way to what helps. **Stop uploading** keeps what has arrived for a day. **Delete what was uploaded** deletes it, and asks first when that was more than 100 MB. After a reload the owner chooses the same file again, and it goes on where it stopped; another file starts at the beginning. The window says that a second download of the same backup is another file. A wrong password for the file does not send it again. What was opened stands in the list as any other backup, with the day until which it stays; when this server has the same backup already, the page says that the file is good.
- On an address that is not encrypted neither window takes a password. Each has the command for a tunnel through SSH and the way to **Domain & Network** instead.

### Where else backups show

- An open database has **Restore from a backup** beside **Duplicate**, with this database chosen.
- In the list of databases a kept one reads "kept from before the restore" or "copy from a backup". Opened, it has the way to this page in place of **Delete database**.
- Below that list **Deleted one by mistake?** opens the same window with the deleted database chosen, or with none when there are several. It is there only when one can come back.
- When the newest backup was downloaded and has the database, the window that deletes it offers **I have the file from today, 02:41 UTC**, and also when only the server knows of the download. A word for one backup does not count for the next. When the server still refuses because of the backup, the window says what to do, and leads to this page where that helps.
- Overview has a sentence only when something is wrong, and the panel after a restore of everything ([Overview](#overview)). While that restore runs, this page shows its steps too, without a button to stop it: root started it, and root stops it. The menu has a dot only while a file is on its way or waits. No page has a badge or a number for backups that is always there.

## Live stats

It answers three questions: is this server fine, what uses it, and is something running out. Path `/stats`, [ADR-020](decisions/ADR-020-live-stats-and-server-care.md).

- The sentence below the title says how long the server has been running and whether something runs out. A service that does not run, a disk with less than 10% free, memory at 90% for a minute and a processor at 90% for five minutes each get one warning with the way to what helps: **Restart it** goes straight to **Restart** on the page Updates and clean-up, **Make room** opens the window of **Free up space**. A clean-up makes room only where the system keeps its files, so a warning about another disk leads to the documentation instead. The warnings hold no number that moves, and a short peak makes none.
- **The last hour** is four charts with one time: processor, memory, network, disk activity. Pointing at any of them shows the same moment in all four, and the numbers beside them are then those of that moment. A finger holds the moment until **Back to now**. The row of times is a slider for the keyboard: arrows move by one point, Page Up and Page Down by five minutes, Home and End to the ends, Escape back to now.
- Processor and memory always reach to 100%. The rates end at a round number that fits the hour, never below 100 KB/s, so a quiet hour looks quiet. What was received and read stands above its line, what was sent and written below. A time without measurements is a gap, not a line.
- **What uses the server** lists the services with their share of the whole processor and their memory. **Everything else** is the system and other programs, so that nothing is hidden.
- **Disk space** says what is free, and what the logs of the server may take of it, with the way to that limit in **Settings**. **This server** says what it is, and how much it received and sent since it started.
- **Free up space** gives back memory and room on the disk in one step. Its window lists the memory that only holds copies of files and each part of the clean-up that is not empty, with its size and what it is; all of it is chosen, and each can be left out. The memory is measured now, the parts on the disk are from the last look, and the window says how long ago that was. It says that no program is stopped, takes the Redgres password, and the page then shows how it goes on and how much was freed, and that the memory chart does not count what was given back. **Make room** opens the same window without the memory, which makes no room on the disk.
- Memory can be freed once in ten minutes. Until then it stands in the window without a check, cannot be chosen, and says "Freed 3 minutes ago. Possible again in 7 minutes."; the rest can go as always. If there is nothing else, the window says that and the same two times. When the wait is over, the box can be checked without loading the page again; it does not check itself.
- After a run the page says what was freed, the memory too, also when the run failed: "Cleaning up worked only in part". Where a second try makes sense, the message has **Free up space**. It does not have it when the same would happen again, and then leads to what helps.
- The window always opens. Where nothing can be freed it says why instead: the server does not answer, the helper is missing (with the command that adds it), nobody has looked yet (with **Look now**), something else is being done, or there is nothing. When the server cannot say what can be freed, the window says so in one sentence and has **Try again**. It follows the server, so the list appears in it as soon as there is one. If the server has changed before the owner confirms, the new sizes stand in place with the old ones below them, and the password is asked for again. The list then comes into view from its start and has the focus, because the message asks to look at it; Tab leads through it to the password.
- **Busiest processes** shows ten, by processor or by memory: the name and the account, never the command line. Processes that look equal keep their places, and nothing changes places while the pointer is on the list.
- The numbers are new every two seconds. **Live** pauses them, and they rest while the tab is hidden. These questions do not count as use of the session. When the server does not answer, the page says since when, steps back and goes on by itself.
- What cannot be measured says **Not measured**, never 0. A server that hides everything still gets a page that says so.
- A screen reader hears a warning, a lost connection and the moment it chose, not every new number.

## Updates and clean-up

It answers whether everything is up to date, what would happen, and what is happening. Path `/updates`, [ADR-020](decisions/ADR-020-live-stats-and-server-care.md).

- The sentence below the title says how many updates wait, how many of them are for security, whether the server needs a restart, and how long ago Redgres looked. **Look again** needs no password. It says "Everything is up to date." only when that is known of Redis as well.
- **Redgres**: what is installed and since when that release exists, and the newest release.
  - When there is a newer one, the page says first what it is about, then **Before you upgrade** with all upgrade notes of every version between, then **What is new**. Several versions stand under their own names. What is new shows three changes, and one of every kind there is; **Show all** opens the rest. Upgrade notes are never folded.
  - Without upgrade notes the page says "The notes name nothing that you have to do." When notes cannot be shown, it says that and links to them. The two never look the same.
  - **What the upgrade touches** says what goes on, what stays, what is replaced, what happens when the new version does not start, and when the last good backup was. The backup stands out only when there is none, it is older than 36 hours, or a database is missing in it. It never blocks.
  - The window names the version, repeats the first sentence of each upgrade note, and takes **I have read the notes** and the password. Without upgrade notes there is no box.
  - After the upgrade **What came with it** is open for ten minutes, and later when asked.
- That a newer Redgres is out is also told by a dot at **Updates and clean-up** in the menu (at **Server** while that is folded), by the version in the owner menu, and by one entry in the line **This server** on Overview. There is no banner and no message, and all of it is gone when the version is installed.
- **System updates**: each package with the version it has and the one it gets; the part that differs stands out. **All updates** or **Security only**. PostgreSQL, PgBouncer, Docker and cloudflared do not say which of their updates are for security; when such updates wait, that stands right below the choice, and the window of **Security only** names what it leaves out. The list is exactly what would be installed. A long list opens in part; **Show fewer** then stays in view and leads back to its start. What restarts PostgreSQL, PgBouncer or Redis stands apart below a box that is not checked and names what goes down. The page takes the name of the system from the server.
  - **The patch of Redis** is one line there, named **Redis**, though it is an image and no package. The box and the window say that it is the patch that this Redgres was tested with, that Redis is away "some seconds, or longer when it holds many GB", and that its keys and users stay. While a backup keeps an update waiting, the step says "A backup is running. The update goes on when it is done."
  - A Redis that is **not as the installer made it** is left alone. The page then says "The system is up to date, but Redis is not." and why, and **What to do** leads to the documentation. Packages that are held back are named apart from it.
  - A Redis that **keeps its users only in memory**, from an installer before 1.3.0, has its update held back too, and the page says why. Every window that would restart it (Redis, the server, an update of Docker) says that all users except `default` go, and has a box to check before the button works. **What to do** leads to the command that puts the users into a file.
  - After an upgrade the page does not call Redis up to date before a look has worked: the look from before did not know the new patch.
  - A Redis that **did not answer or does not run** gets "Whether Redis needs an update is not known", in the first sentence too when nothing else waits, with the same way to the documentation.
  - An upgrade is made by the job of the version from before, which does not know the new patch of Redis. The page that loads after it therefore asks for one look by itself. It goes on showing the result of the upgrade, asks once only, and shows no error of its own when that look does not begin.
- **Clean-up** (`care-clean`) and **Restart** (`care-restart`) can be opened from elsewhere: their heading comes to stand below the top bar and gets the focus, as the parts of Settings do.
- **Clean-up**: the four parts on the disk with their size and what they are. A part with nothing in it cannot be chosen. The memory is only on **Live stats**.
- **Restart**: one service, or the server, each with what is away meanwhile. While a backup runs, PostgreSQL, Redis and the server wait for it, and the step says "A backup is running. PostgreSQL restarts when it is done." One that still runs the version from before an update says so. PostgreSQL also says "Some of its settings wait for a restart." when that is the case, for example after an update brought other numbers of connections ([ADR-033](decisions/ADR-033-limits-for-many-websites.md)).
- Every action asks in a dialog that says in one or two sentences what happens and what goes down, takes the Redgres password, and has a button named after the action.
- While an action runs, its step and its time stand at the top, the output on demand, and the other actions wait. If the console goes away with the action, the page says that this is expected, keeps asking and shows the result when it is back. After five minutes it says where else to look. After an upgrade of Redgres it loads itself again.
- A result is news for ten minutes and then one quiet line at the end of the page. A failure says what that means for the server and what to do next. When a part of the work was done all the same, the title says **worked only in part** instead of **did not work**, and the text says which part: what a clean-up freed, or how many updates are installed though Redis is not. It says that Redis runs with the version from before only when it does. When the last look failed, the page says why and keeps showing what the look before it found. A package server that does not answer and a package source that is broken look the same to Redgres, so the text names both, and the output below it names the source. When no look has ever come to its end, it does not call anything up to date.
- Where the helper is missing, the page has the command that adds it. On a system whose packages Redgres does not know, one sentence says so, and restarts and the upgrade of Redgres still work.

## pgAdmin and Redis Insight

Each tool has a page of its own below its engine. It answers what the tool is for, what to enter there the first time, and who opened it.

- The first sentences also say that what is done in the tool passes none of the checks of this console and is not in **Audit**.
- **Open pgAdmin** and **Open Redis Insight** open the tool in a new tab through a one-time link. The page never shows the link. Overview has the same two buttons.
- A tool without an address has no such button. The page says so and leads to **Domain & Network**.
- If the browser blocks the new tab, the page asks to allow pop-ups.
- **Reveal login** opens a ticket with the e-mail address, the password and the master password of pgAdmin. It can be revealed again. Without a login on the server there is no button, and one line says why.
- **The first time** shows the host and the port to enter, and leads to the page the account comes from. **See every step** opens the documentation at that place.
- **Recent activity** shows when this tool was opened and its login revealed, at most six of the newest 100 audit events. It is read when the page opens, after each use, and when the owner comes back to the tab. It is not polled.

## Domain & Network

It is a sequence. The current step is open, finished steps shrink to their title and its value, and later steps wait. The value stands beside the title, and below 600px under it, the same for every step.

1. **Choose who manages your DNS**: Cloudflare or manual.
2. **Connect Cloudflare**: store an API token on the server.
3. **Name the addresses**: zone, server address and five host names suggested from the zone.
4. **Say who may sign in**: up to eight e-mail addresses.
5. **Get the certificates**: issue them. If Let's Encrypt limits requests, the button waits and the time stands below it.
6. **Close the setup address**: open the console at its own address and sign in there. That closes port 8989 by itself and ends this step. Closing it by hand is the second way, and asks for the console's host name. If the page is itself open on that address, it no longer works afterwards: it then shows only that the address is closed, and the link to the console's own address.

With manual DNS, step 2 falls away, and **Add the records and protect the console** replaces steps 4 and 5. If the owner chose OAuth, **Connect Cloudflare OAuth** comes before the certificates, and it is there again after a return from Cloudflare that did not work. It asks for the client ID, the client secret and, once, the Redgres password.

- **Status** has one line that says when the certificate, the address and Cloudflare were checked, and stands there from the start. What is wrong comes below it, what does not work or is not protected now before what will go wrong, each with the button that repairs it: **Get it again** for the certificate, **Replace the token**, or the link to Access at Cloudflare. While all is well there is only **Certificate valid until 3 April 2027** beside the address of the databases, and **API token, accepted**. What could not be asked reads **not checked**, never as good or bad. How long Let's Encrypt wants to wait stands in the sentence and not on the button, where it does not fit on a phone. A refusal of **Get it again** stands below the warnings, also while the steps are shown. The steps and the addresses never say the opposite of a warning: while everybody reaches the sign-in page the step **Say who may sign in** is open again, and a certificate that ran out is not called ready for Redis.
- **Replace the token** stands on the page as long as a domain is connected with Cloudflare, also while a disconnect is not finished. It asks for the new token and the Redgres password, and says how the trial renewal went.
- The steps of a failed renewal are not shown twice: once the status says why it failed, the list of steps leaves.
- Redgres does not test the console's address before the setup address closes. The owner's sign-in there is the proof that it works; closing by hand rests on the owner's word ([ADR-024](decisions/ADR-024-setup-address-until-the-domain-works.md)).
- Every message for a failed step says what to do next, in the page and from the server. So does **Verify public DNS**, in one sentence for each address.
- Token and secret fields are cleared after sending. When only the Redgres password was wrong, nothing was stored, so the page clears that password alone. A stored token is never shown again.
- If Cloudflare already has entries for these names, nothing changes until the owner confirms **Replace existing Cloudflare entries** by typing the console's host name.
- "Cloudflare OAuth is connected." shows only when the server holds the credential, whatever the return address says. When it did not finish, or the account at Cloudflare does not have this domain, the authorization of before stays and the page says so.
- The Redis address reads **Reserved. Redis cannot be reached from outside in this version.** Its certificate reads **Certificate ready, not in use yet**; it is not called a working endpoint.
- While an operation runs, its steps show as **Waiting**, **In progress**, **Done** or **Failed**. An unknown step or raw error text is not painted.
- If a background read of the state fails, the last known state stays.
- **Disconnect domain** asks for the console's host name. It shows the command that opens the console afterwards. If the server still has cleanup to do, the page says so and it can be repeated. If a copy of the Cloudflare token may remain on the server, the page says that too.

The server side of each step is in [DOMAIN_AND_NETWORK.md](DOMAIN_AND_NETWORK.md).

## Terminal

A root shell on this server. The rules behind it are in [ADR-016](decisions/ADR-016-terminal-and-logs.md); the messages in [API.md](API.md).

- **Off**: the page says what the password is for and shows the one command that turns it on, with **Copy** and **Check again**. The console cannot turn it on by itself.
- **Not encrypted**: the console was opened over plain HTTP. The page says to connect a domain first and links to Domain & Network, or to use the SSH port forward, whose command it shows.
- **Ready**: one password field, **Your Redgres password**, and **Connect**. Password managers offer the entry of the sign-in page. Above it one sentence says what follows: every command runs as root on the named server. If a shell is still running, the sentence says since when, and the button reads **Reconnect**. The attempt that is one too many locks the button at once, with the same message as on the sign-in page. The name `root@host` stands in the frame only once it is known.
- **An older password**: when the typed password is right for the console but the terminal still has the one of before, the page says exactly that and shows the command that brings them together.
- **Open**: the terminal takes the whole workspace. One line above it holds the name `root@host`, the state, **Commands**, the text size and **End**. The theme follows the console, light or dark.
- **Commands** opens a list beside the terminal, below it in a window narrower than 1024px: every command of the documentation that works in there, grouped and filtered by typing, each shown whole. The commands that need SSH (turning the terminal on, removing Redgres) are left out. In a window that is also lower than 560px it covers the terminal until it is closed or a command is chosen. Choosing one puts it at the prompt and does not run it. Placeholders such as `NAME` are selected in words, not filled in.
- The connection survives a change of page: Terminal can be left and opened again without the password. Its entry in the navigation then carries a mark. A reload or a new tab asks again.
- **Connection lost**: the screen stays, and the state says that Redgres is trying again, on a phone in one word, **Reconnecting**. After two minutes it asks for the password.
- **Locked** after 30 minutes without typing, and when the password was changed on the server: the screen is covered, the shell goes on, the password opens it. The heading names the state (**Locked**, **Opened elsewhere**, **Connection lost**), and the sentence below says why.
- **Ended**: the last output stays readable, a line says why it ended, and **New shell** starts over.
- **End** asks only when a command is running. Sign-out disconnects; a command that is running goes on, and the page says so when it is opened again.
- A command chosen while a program runs is not inserted: the page shows it with **Discard** and **Insert anyway**.
- Pasting several lines asks first when the program in the terminal would run them at once.
- All keys go to the shell, Tab as well. Ctrl+Shift+Up (⌘⇧↑ on a Mac) leaves the terminal for the line above it; the name of the terminal says so to a screen reader. Ctrl+C copies when text is marked and interrupts when none is. Ctrl+W closes the tab in every browser, so while the shell has the keys the browser asks first.
- The first Tab stop of the line above is **Read the output aloud**, visible only when it has the focus. It turns on announcements for screen readers, which would be noise for everyone else.
- When more was printed during a lost connection than the server keeps, a line says that output was left out, and the newest part follows.
- On a phone a row of keys stands above the keyboard: Esc, Tab, Ctrl, the arrows, and a pipe.

## Logs

What each part of the server writes down, one log at a time.

- The sources stand in a list, grouped as Redgres, PostgreSQL, Redis, Tools and Server, each with its own log. A source that does not exist on this server is listed last and says **Not on this server**. Below 1280px the list is a field to choose from, so that the lines keep the width.
- A log opens at its newest lines and is **live**: new lines appear every two seconds. Scrolling up or marking text holds the view still and counts what arrived; **Newest** goes back down. The button **Live** pauses it, and it rests while the tab is hidden. New lines that appear by themselves do not count as use of the session, so an open page is signed out like an idle one.
- Each line has its time, a word and mark for warnings and errors, where it came from, and its text in the fixed-width face. The DETAIL, HINT and STATEMENT lines that PostgreSQL writes after an error stand under it, without a mark of their own. A long line is cut to one row until it is opened; only a line that is cut, or under the pointer or the focus, has a chevron. A day line, "28 Dec 2026, UTC", stands at the start and between two days. Times are in UTC, like every time of the console, so a peak in **Live stats** or an entry of **Audit** is found here at the same time; the whole stored time is in the title.
- Where a line came from has its own column when the lines differ, and always in **Database server**, where it is the role and the database. When all lines share one origin it stands once, beside the name of the log. The journal is a store, not an origin, and is not named.
- Filters: **All**, **Warnings**, **Errors**; a time (15 minutes, 1 hour, 24 hours, 7 days, everything); a text. Matching text is marked. The filter in use is said in the empty state: "No errors in the last hour."
- Scrolling to the top loads older lines. When the server stopped a long search early, the page says so and offers **Look further back**.
- **Copy** takes the lines on the page, **Save** writes them to a file.
- Hidden secrets read `[hidden]`. The page says once, under the list, that a log can still hold project data, and leads to the limit of the logs in **Settings**.

## API and MCP

Lets a script or an AI assistant work with the server. The rules behind it are in [ADR-017](decisions/ADR-017-api-keys-and-mcp.md); requests and messages in [API.md](API.md). Two views with an address each: **Keys and connection** and **Reference**.

- **Keys** is a ruled list: name and first characters, what the key may do in words, last use (when, and from where), when it ends, **Delete**. In its last 14 days a key says **Ends soon**. An expired one stays and says **Expired**. Ten are shown, and a button shows the rest.
- **New key** stands at the top from the start and waits for the list, so nothing below it moves when the keys arrive. An empty list explains what a key is for and has no second button. It asks for a name, the rights, the days (90 at first) and the owner password. The rights stand in one grid: Read, Create and set up, Show and renew passwords, Change and delete, each for PostgreSQL and Redis; Logs and Audit log below it. Read is ticked at the start. A list follows the ticks and says what comes of them, one line for each, the gravest first: that passwords reach it in plain text and open the data past the other rights and the switches, what it can change and which switches are on now, that no switch guards Redis users, and that what an assistant reads goes to the company that runs it.
- The new key is shown once, between the list and **Connect**, with the rules of a one-time password: leaving asks first until the key, or a setting that holds it, was copied, and it is gone from the page after every way out. While it is shown, the settings of Claude Desktop and the headers are copied with the whole key and the button says **Copy with key**; on the page the key stays short there. Without it they hold `YOUR_KEY`.
- On an address without encryption no key can be made. The page says why, shows the SSH command and links to **Domain & Network**. Deleting works there too.
- Deleting asks once and without a password, because whoever finds a key in the wrong hands must be fast.
- **Connect** has two choices, the way (**Through the domain**, **Through SSH**) and the client, and answers with a short numbered list. Secrets go into environment variables where the client reads them: one command asks for them, so they do not stay in the history of the shell, and on macOS and Linux keeps them in `~/.redgres-env` with mode 600. Only Claude Desktop keeps the key in its own file. Files are named as the chosen system names them. Through the domain the first step is the service token of Cloudflare Access. Without a domain that way says what is missing.
- **Reference** is made from `/api/v1/openapi.json`, so it cannot disagree with the server. A row has the method, what the call does, its path and the right it needs; opened, it has the details, the switch that must be on, the MCP tool, the fields and an example for the shell of this computer (PowerShell on Windows). Search looks for every word in all of that; calls that have the words in their name stand first. An example for PowerShell that sends something begins with a line that sets UTF-8: without it PowerShell 5.1 sends `?` for a letter such as ü, or bytes before the text that make it no JSON, depending on the code page of the window. Calls that no key may use stand last, below the reason. The arrow keys, Home and End move between the rows.

The settings were compared with these pages on 23 December 2026. Compare again before changing one:

| Client | Page | Tried against a server |
|---|---|---|
| Claude Code | <https://code.claude.com/docs/en/mcp> | Yes, `claude mcp list` connects |
| Claude Desktop | <https://modelcontextprotocol.io/docs/develop/connect-local-servers>, <https://www.npmjs.com/package/mcp-remote> | No |
| Cursor | <https://cursor.com/docs/mcp> | No |
| VS Code | <https://github.com/microsoft/vscode-docs/blob/main/docs/agents/reference/mcp-configuration.md> | No |
| Codex | <https://developers.openai.com/codex/mcp> | Its settings are accepted; no call was made |
| Service token | <https://developers.cloudflare.com/cloudflare-one/access-controls/service-credentials/service-tokens/>, <https://developers.cloudflare.com/cloudflare-one/access-controls/policies/> | No |

## Settings

Who may connect, what this console may change, how much it keeps, and where it writes to the owner, on one page to scroll. The pages that show one of these lead here to change it.

- Five parts with one heading each: **PostgreSQL**, **Redis**, **Logs and records**, **Alerts**, **Your sign-in**. A setting is a row: its name and what it means on the left, what changes it at the right edge. From 1280px the heading of a part stands beside its rows.
- What lets more in or deletes something asks for the Redgres password. The way back does not. Under **Alerts** every change asks, because each could silence a warning.
- Security overview and the connection URLs lead to PostgreSQL, Logs, Audit and **Disk space** on Live stats to Logs and records. The page then opens at that part: its heading stands below the top bar and has the focus, and what loads above it does not push it away. It jumps there and does not glide. From the menu the page opens at its top.
- Each part loads on its own, and what has loaded is usable, with one exception: a switch cannot be used before the row about access from other computers above it has its answer, because that row grows with it. So a switch never moves once it can be used. After ten seconds without an answer the row says so with **Try again**, the switches can be used, and a later answer waits until the owner asks for it. While access is being changed they wait as well.
- If the switches could not be loaded, one message at the top with one **Try again** speaks for all that is missing, and each part names it, for example "The switches are not loaded." If the switches are there, a part that did not load says so at its own place, where the message moves none of them.

### What this console may change

- **PostgreSQL** and **Redis** hold the six permissions of [Changing stored data](#changing-stored-data) as switches. Turning one on asks for the Redgres password; turning one off does not. If turning off fails, the switch stays on and the reason stands below its name.
- A switch that the server configuration sets says so and cannot be moved.

### Access from other computers

- The first row of PostgreSQL says what is in force, in the words of Security overview, and what that means.
- Open, it shows who may connect, the address and ports, and what the certificate is worth. A self-signed one encrypts but proves nothing, and the text leads to **Domain & Network**. One line says that a firewall of the hosting provider has to let the ports pass as well, because Redgres cannot see it. Where the server itself has no active firewall, one sentence says that PostgreSQL alone turns other addresses away; it stands in the dialog as well, below the list, and not where every address may connect. More than seven addresses are cut to six until the owner asks for the rest.
- **Open access** and **Change** ask for the address of this server, for who may connect, and for the Redgres password. With a domain the address is decided and the field cannot be changed.
- "Only these addresses" is always the preselected choice, also when every address may connect now. "Every address" says that only the passwords then keep strangers out. Typing `0.0.0.0/0`, or a network shorter than `/8` (IPv6: `/16`), into the list is refused and points at that choice.
- One press adds the address the browser comes from, and one the two networks from which Docker gives the containers on this server their addresses, `172.16.0.0/12` and `192.168.0.0/16`. A list that has only one of them is offered the other. A browser that came over IPv6 gets a hint, because a program can come over IPv4.
- A field is judged after it was left or sent, not while it is typed. A refusal of the server stands at the field it is about.
- Closing the dialog after addresses were typed asks **Close without keeping it?**, as rows and keys do.
- Before the owner confirms, the dialog says that PostgreSQL and PgBouncer restart and every open connection breaks for some seconds.
- **Close access** asks once and takes no password, because it only makes the server safer.
- While the change is made, the row says so, with what happens to connections when it opens, changes or closes, and asks the server every two seconds, also after the page is loaded again. No answer and 503 are expected then and are not shown as an error; after ten seconds the text says that the server does not answer yet.
- A change that failed is reported below what is in force, with the reason and what to do. The next attempt starts from what was entered, without the password. After a closing that failed the text never says that all is as before: it names what still lets others in and asks to close it again, or says that it is closed all the same.
- When Redgres closed access by itself, the row says so first, then why and what to do; Security overview says it in a few words. When the closing failed, it says what still lets others in. When the rules have not been renewed for more than two hours, it says since when and what that means.
- A PostgreSQL that Redgres did not install has no button. The row says why and opens the documentation at **Open it by hand**, or at **Close it by hand** when something listens for other computers.
- The password is dropped from the page with every answer.

### Logs and records

- Each row shows what is there now: what the server logs take (system, and PostgreSQL with PgBouncer), and how many audit entries there are since when. The owner chooses the most the server logs may take (256 MB to 5 GB) and how long the audit log is kept (30 days to 1 year, never more than 100,000 entries).
- More is saved at once. Less deletes records, so a dialog says what goes and asks for the Redgres password; **Cancel** puts the old choice back. While one choice is being saved, that field takes no other.
- The logs are checked every hour and can pass the limit in between, so the page does not promise a hard limit.
- If the size of the logs cannot be read, the page says so and the choice still works. If counting again fails, the last answer stays below the message.

### Alerts

[ADR-031](decisions/ADR-031-messages-when-something-is-wrong.md). For somebody who has never heard of a webhook: the words are "a way", "a message" and "a watch service", and each kind says in the dialog what to do at the other side.

- **Messages** says when one comes, and has **Add a way**. While there is no way, that is the one primary button of the part. At five ways it cannot be used, and the row says why.
- Each way is a row of its own, named after where it goes ("E-mail to you@example.com", "ntfy at ntfy.sh"). Below the name stands when the last message arrived, or in red why it did not and what to do. **Test**, **Change** and **Remove** stand at the right edge.
- **Watch service** says why one is needed at all: a server that is down cannot write to anybody.
- **Sign-ins from a new address** is a switch, and **Name of this server** says what stands in every message.
- One dialog adds a way: the kind first, what to do at the other side in at most three steps, the fields, the Redgres password last. What the server finds wrong stands at the field, which gets the focus, and the Redgres password stays. After **Save and send a test** the dialog closes, and how the test went stands in the row.
- A secret is never shown again. The field is empty, and says "Leave it empty to keep" with the last four letters. On an address that is not encrypted the dialog only says why it takes no secret there, as the download of a backup does.
- **Remove** and turning off the messages about new addresses say in the dialog that one last message tells of it.
- A test needs no password. A message that was sent is not said to have arrived, because only the owner can see that.
- One line at the end says that these settings are in no backup and not in the file for a new server. If the file with them is damaged, a warning at the top of the part says that nobody is told anything.

### Your sign-in

- It says what the password opens and what changing it ends, and **Change password** opens the same dialog as the owner menu.
- **Second step at sign-in** says whether it is on, since when, and how many recovery codes are left. With three or fewer, **New recovery codes** is the strong button.
- **Turn on** leads through three windows: the password; the QR code, the key as text and one code of the app; the ten recovery codes with **Copy all** and **Save as a file**. Closing the last one asks first until the codes were copied or saved. Nothing is on before the code was right. When the answer to that code gets lost, the window says that it may be on already, and the row asks the server again as soon as the window closes.
- **Turn off** and **New recovery codes** ask for the password and a code.

## Documentation

- The contents are grouped: **Start**, **PostgreSQL**, **Redis**, **Server**, **Help**. An article is complete: what the thing is, what to do step by step, what can go wrong.
- A server command stands below its title in the full width of the text, with **Copy** and **Put into terminal** under it. The second opens the terminal with the command at the prompt, not run. One that alters the server says **Makes a change.** before the command, one that stops a service or ends connections **Causes an interruption.** All others only read. The list of commands in the terminal uses the same words and colours. A long command wraps between words, never inside a path, unless the path alone is longer than the line, and the rest of the line stands a little to the right. What is copied is the command itself.
- Program code, commands for another computer, and commands that turn the terminal on or remove Redgres have **Copy** only.
- A command opened from Search has a quiet ground until the next press, so that it can be found in the list.
- **All commands** lists every command on one page, by subject, with the field **Filter commands** at the top. While something is typed there, the list of subjects is hidden. The contents have no filter: five groups are quick to read, and Search finds the rest.
- An article with four headings or more lists them under **In this article**, from 1540px beside the text. **Previous** and **Next** at the end follow the order of the contents.
- Five articles belong to backups: **Backups**, **Restore a database**, **Move to another server**, **Open a backup file without Redgres** and **Restore by hand**, which is for the day the console does not run. The page Backup and restore leads to the third one, and after a copy was made to **Take back only some rows** in the second.
- Articles name buttons, pages and logs exactly as the console does, and commands exactly as the installed release does.
- From 1280px the article stands beside the contents, which stay in view and scroll on their own. Below, it replaces them and **Back to documentation** returns.
- An article is a step in the browser history: Back returns to the list, on the article it came from, and a reload keeps the article open.
- Articles and commands are part of the application. The commands are data (`web/src/features/docs/commands.ts`), so that the articles, **All commands** and the terminal show the same. They are written for Ubuntu and Debian; `commandsRhel.ts` replaces what AlmaLinux needs differently. The console knows the system of the server (`system` in `GET /api/v1/session`) and shows only its commands, without a switch. A sentence that is true on one kind of system only stands in `<On system="…">`; everywhere else the text says “the system”.

## Accessibility

- Everything works with a keyboard and has a visible focus ring. A button that waits keeps the focus. When what had the focus is gone, the part of the page around it has it.
- State is always a word. Colour and shape only support it.
- In the high contrast colours of the system, marks, switches, choices, the open entry of a list and the edges of what floats stay visible, and the three states of the health mark differ by shape.
- Every field has letters of 16px on phones and for touch, so that no browser zooms into the page. The keyboard of a phone corrects no name, address or value, and no password that is shown (`fields.test.ts`).
- A list to choose from keeps its entries and their order while it has the focus. Safari goes by the place of an entry and says nothing when the next choice has the place of the last one. A backup that ends while **Restore** is open comes into the list when the focus leaves it.
- When a dialog closes, the focus goes to what opened it, or to its row or list when that is gone. Safari gives no focus to a button that is pressed with a mouse or a finger, so the console remembers what was pressed.
- A finger that stays on a button for a moment marks none of its words. In Safari it did, and after about half a second the press was lost.
- Every field has a label, and its problem is tied to it. Errors are announced.
- While the drawer, search or a dialog is open, keyboard focus stays inside it.
- At 200% zoom and on a 320px phone no page scrolls sideways. Wide tables scroll inside their own frame, or become labelled lists.
- Values that are old because the server does not answer lose their colours and stay as easy to read as before.
- With reduced motion, nothing slides, draws or spins.

The viewports and checks are in [TESTING.md](TESTING.md).
