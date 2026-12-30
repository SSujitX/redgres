import { DocLink, Example, H2, Lead, Term, Terms, Ui } from "../articleParts";

const webMessage = `{
  "from": "redgres",
  "server": "db1",
  "kind": "trouble",
  "serious": true,
  "at": "2026-12-28T12:03:00Z",
  "title": "db1: Redis does not answer",
  "text": "Redis does not answer, so caches, sessions and queues do not work. ...",
  "findings": [
    {
      "id": "redis_down",
      "level": "serious",
      "since": "2026-12-28T12:00:00Z",
      "over": false,
      "text": "Redis does not answer, so caches, sessions and queues do not work.",
      "help": "What to do: ..."
    }
  ]
}`;

function Site({ children }: { children: string }) {
  return (
    <a href={`https://${children}`} target="_blank" rel="noreferrer">
      {children}
    </a>
  );
}

export function AlertsArticle() {
  return (
    <>
      <Lead>
        Redgres checks this server every minute. When something goes wrong, it writes to you, so you do not have to open
        the console to find out. You choose where the message goes: e-mail, Telegram, Discord, Slack, ntfy or any web
        address.
      </Lead>
      <H2>Set it up</H2>
      <ol>
        <li>
          Open <Ui>Settings</Ui> and go to <Ui>Alerts</Ui>.
        </li>
        <li>
          Choose <Ui>Add a way</Ui>, then where to write to you. If you are not sure, take e-mail, or ntfy for a message
          on your phone without an account.
        </li>
        <li>Enter what is asked there. A section below shows every step for each of them.</li>
        <li>
          Choose <Ui>Save and send a test</Ui>. Look whether the message has arrived. If not, the page says why.
        </li>
      </ol>
      <p>
        There can be five ways at once, and every message goes to all of them. Then set up a watch service as well: a
        server that is down cannot write to anybody. The steps are below, under{" "}
        <DocLink to="alerts" at="When the whole server is down">
          When the whole server is down
        </DocLink>
        .
      </p>
      <H2>What Redgres checks</H2>
      <Terms>
        <Term name="Services">
          PostgreSQL, PgBouncer, Redis, pgAdmin or Redis Insight does not answer three times in a row. Or one of the
          first three runs and refuses: all its connections are in use, for example, or it is still starting.
        </Term>
        <Term name="Disk">
          Less than 10% or less than 2 GB is free where the databases, the backups or the system lie.
        </Term>
        <Term name="Memory">More than 90% has been in use for ten minutes.</Term>
        <Term name="PostgreSQL">
          90% of the connections for websites are in use, or 75% of the room that all databases share for their locks.
        </Term>
        <Term name="Redis">
          It is more than 90% full and refuses to store more when it is full, or it cannot save its data to the disk.
        </Term>
        <Term name="Backups">
          The last one did not work or lacks something, the last restore test failed, or there is no new one. If you
          have a place for copies outside of this server: they have not worked for 45 minutes, or the newest one is too
          old.
        </Term>
        <Term name="Domain">
          The certificate of the databases runs out in three weeks or less and no newer one is in use, or programs
          refuse it. Cloudflare does not take the token any more. Or everybody can reach the sign-in page, because no
          other sign-in is in front of it.
        </Term>
        <Term name="Updates">
          There have been some to install for more than 14 days, or the server has needed a restart for more than three
          days.
        </Term>
        <Term name="Sign-ins">
          Somebody typed your right password and did not get past the code of the second step. Ten sign-ins were refused
          within one hour. Or somebody signed in from an address that is not in the audit log of the last 90 days, which
          you can turn off.
        </Term>
      </Terms>
      <p>
        <Ui>Overview</Ui> shows the same sentences at the top, each with the page that helps. The mark in the top bar
        counts them: <Ui>Needs a look (2)</Ui>. It is <Ui>Healthy</Ui> only when there is none.
      </p>
      <p>
        Some things are only good to know, for example that no copies of your backups leave this server. You hear of
        them once, and the mark does not count them.
      </p>
      <H2>When a message comes</H2>
      <p>
        One comes when something goes wrong, one every day while it lasts, and one when it is over. What goes wrong at
        the same time stands in one message. If a service stops and starts again and again, you hear about it once and
        not every few minutes.
      </p>
      <p>
        Every message begins with the name of the server, which you can change in <Ui>Settings</Ui>. It says what is
        wrong, since when, and what to do. It never contains a password.
      </p>
      <p>
        When a way is changed or removed, or the messages about new addresses are turned off, one last message goes out
        with the settings from before. It says from which address that was done. So somebody who has your password
        cannot turn the messages off without a word to you.
      </p>
      <H2>E-mail</H2>
      <p>
        Redgres sends through a mailbox that you already have, as a mail program does. You find the name of the mail
        server and the port in the help of your mail service, under SMTP or outgoing mail.
      </p>
      <Terms>
        <Term name="Mail server">
          For Gmail it is <code>smtp.gmail.com</code>.
        </Term>
        <Term name="Port">
          587 works with most. Many hosting companies block it to stop spam, and 465 too. Then ask your mail service
          whether it also takes 2525.
        </Term>
        <Term name="Password">
          Gmail and many others do not take your usual password here. In the settings of your account there, turn on the
          second step at sign-in, then make an app password and enter that.
        </Term>
        <Term name="Sender">Most services accept only the address of the mailbox itself.</Term>
      </Terms>
      <p>
        Redgres sends only over an encrypted connection, and only if the certificate of the mail server is valid. If the
        first message lies in the spam folder, mark it as wanted.
      </p>
      <H2>Telegram</H2>
      <ol>
        <li>
          In Telegram, search for <Ui>@BotFather</Ui> and write <code>/newbot</code>. It asks for a name, and for a user
          name that ends with <code>bot</code>.
        </li>
        <li>Copy the token from its answer. It is a long line with a colon in it.</li>
        <li>
          Open your new bot with the link in the same answer, and press <Ui>Start</Ui>.
        </li>
        <li>In Redgres, enter the token. Leave the chat empty: Redgres asks Telegram which one it is.</li>
      </ol>
      <p>
        For a group, add the bot to the group last, just before you save. Make a bot for Redgres alone: if another
        program reads what is written to it, Redgres cannot find the chat. If somebody else wrote to the bot too,
        Redgres does not choose a chat and asks you for its number. A new bot is the easier way then.
      </p>
      <H2>Discord</H2>
      <ol>
        <li>
          In Discord, open the settings of the channel, then <Ui>Integrations</Ui>, then <Ui>Webhooks</Ui>. You need the
          right to manage webhooks there.
        </li>
        <li>
          Choose <Ui>New Webhook</Ui>, then <Ui>Copy Webhook URL</Ui>.
        </li>
        <li>In Redgres, enter this address.</li>
      </ol>
      <p>A webhook is an address that writes into the channel whatever is sent to it. So keep it secret.</p>
      <H2>Slack</H2>
      <ol>
        <li>
          At <Site>api.slack.com/apps</Site> choose <Ui>Create New App</Ui>, from scratch, and your workspace.
        </li>
        <li>
          Open <Ui>Incoming Webhooks</Ui> and turn it on.
        </li>
        <li>
          Choose <Ui>Add New Webhook to Workspace</Ui>, choose the channel, and copy the address.
        </li>
        <li>In Redgres, enter this address.</li>
      </ol>
      <H2>ntfy</H2>
      <p>
        ntfy brings a message to your phone, without an account. Messages go to a topic, and everybody who knows its
        name can read them. That is why Redgres suggests a name that nobody can guess.
      </p>
      <ol>
        <li>
          Install the app ntfy on your phone, or open <Site>ntfy.sh/app</Site> in the browser.
        </li>
        <li>
          In Redgres, choose <Ui>ntfy</Ui>. The address there ends with the name of the topic.
        </li>
        <li>In the app, subscribe to the topic with this name.</li>
      </ol>
      <p>
        If you run ntfy yourself, enter its address with the topic. A topic that is protected needs an access token too.
        An address with <code>http://</code> works only for a server in your own network.
      </p>
      <H2>Another web address</H2>
      <p>
        For a program of your own, or a service that takes JSON. Redgres sends every message there with POST. Any answer
        from 200 to 299 means that it arrived. Without one within 15 seconds Redgres sends the message again later, so
        answer first and work after that. Redgres follows no redirect, and never calls <code>localhost</code>.
      </p>
      <Example title="What is sent">{webMessage}</Example>
      <Terms>
        <Term name={<code>kind</code>}>
          <code>trouble</code> when something begins, <code>reminder</code> once a day while it lasts, <code>over</code>{" "}
          when something works again, <code>changed</code> after the settings of this way were changed, and{" "}
          <code>test</code>.
        </Term>
        <Term name={<code>level</code>}>
          <code>serious</code>, <code>look</code> for what can wait a day, and <code>note</code> for what is only good
          to know.
        </Term>
      </Terms>
      <H2>When the whole server is down</H2>
      <p>
        Then nothing on it can write to you. A watch service on another computer can. Redgres calls an address there
        every five minutes. When no call comes, the service writes to you.
      </p>
      <Terms>
        <Term name="healthchecks.io">
          Free for a few servers. Make a project and choose <Ui>Add Check</Ui>. Set the period to 5 minutes and the
          grace time to 15 minutes. Copy the ping URL.
        </Term>
        <Term name="Better Stack">
          Has a free plan. Open <Ui>Heartbeats</Ui> and choose <Ui>Create heartbeat</Ui>. Expect one every 5 minutes,
          with a grace period of 15 minutes. Copy the address.
        </Term>
        <Term name="Uptime Kuma">
          Free, on another server of yours. Add a monitor of the type <Ui>Push</Ui> with an interval of 300 seconds and
          three retries. Copy the push URL.
        </Term>
      </Terms>
      <p>
        Then open <Ui>Settings</Ui>, choose <Ui>Set up</Ui> beside <Ui>Watch service</Ui>, and enter the address. Tell
        the service itself where to write to you.
      </p>
      <p>
        These three are also told when something serious goes wrong while the console still works, such as PostgreSQL
        that does not answer. Another service gets no more calls then, so it reports the server as well.
      </p>
      <p>
        When PostgreSQL or Redis does not come up after a restart of the server, the console does, and tells you itself.
        Sign in as always: <Ui>Overview</Ui> says what is wrong, and <Ui>Logs</Ui> has the reason. See{" "}
        <DocLink to="services" at="If a service does not start">
          If a service does not start
        </DocLink>
        .
      </p>
      <p>
        During an update or a restart the calls stop for a minute or two. That is what the 15 minutes are for. Before
        you turn off the server for longer, pause the check there.
      </p>
      <H2>If nothing arrives</H2>
      <p>
        <Ui>Settings</Ui> shows below each way when the last message arrived, or why it did not. <Ui>Test</Ui> tries it
        again. While a way does not work, Redgres goes on trying, at least once an hour, and says so at the top of{" "}
        <Ui>Overview</Ui> and on the other ways. When it works again, a message there says that too.
      </p>
      <p>
        If the page says that the test is sent and you see nothing, look into the spam folder, and check whether the app
        may show notifications.
      </p>
      <H2>Where this is stored</H2>
      <p>
        The passwords, tokens and addresses lie in <code>/var/lib/redgres/secrets/alerts.json</code>, which only Redgres
        and root can read. The page shows only the end of them. They are in no backup and not in the file for a new
        server, because whoever has such a file could then write to you in the name of this server. On a new server you
        set the alerts up again.
      </p>
    </>
  );
}
