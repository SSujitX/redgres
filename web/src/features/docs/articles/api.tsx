import { curl, type Call } from "../../api/clientSettings";
import { Cmd, DocLink, Example, H2, Lead, Term, Terms, Ui } from "../articleParts";

/** The console at the end of an SSH connection. */
const local = "http://127.0.0.1:8790";
const firstCall: Call = { method: "GET", path: "/api/v1/status" };

export function ApiKeys() {
  return (
    <>
      <Lead>
        An API key lets a script or an AI assistant do much of what this console does, without your password. You choose
        what each key may do, and every key ends by itself.
      </Lead>
      <H2>Make a key</H2>
      <ol>
        <li>
          Open <Ui>API and MCP</Ui> and choose <Ui>New key</Ui>.
        </li>
        <li>Give it a name that says who uses it and where. Make one key for each computer and each script.</li>
        <li>Tick what it may do. Begin with Read. You can always make another key that may do more.</li>
        <li>Choose when it ends, and enter your Redgres password.</li>
        <li>
          Copy the key. It is shown once. The steps under <Ui>Connect</Ui> say where it goes.
        </li>
      </ol>
      <p>
        You can make a key only over an encrypted way: on your domain, or through SSH. A key that crosses the internet
        unencrypted is not yours alone any more.
      </p>
      <H2>What the rights mean</H2>
      <Terms>
        <Term name="Read">
          See databases, tables, rows, Redis users, keys and values. For PostgreSQL also the page <Ui>Activity</Ui>,
          with the queries that run now.
        </Term>
        <Term name="Create and set up">
          Make databases and Redis users, and set how many connections the user of a database may hold. For Redis it
          also covers changing what a user may do, and turning users on and off.
        </Term>
        <Term name="Show and renew passwords">
          Show the saved password of a database or of a Redis user, or replace it.
        </Term>
        <Term name="Change and delete">
          Add, change and delete rows, empty tables, delete databases, change and delete Redis keys, delete Redis users.
        </Term>
        <Term name="Logs of the server, Audit log">Read these two. Logs can hold addresses, names and errors.</Term>
      </Terms>
      <p>
        Every key can also see the state of the services, the backups and the switches. The rights of a key cannot be
        changed later.
      </p>
      <p>
        The switches in <Ui>Settings</Ui> stay a second lock: a key deletes a row only while <Ui>Delete rows</Ui> is on.
        No switch guards Redis users.
      </p>
      <p>
        A key deletes a database only when the newest backup has been copied to another place, by Redgres or by a
        command of yours. If you downloaded it instead, delete the database in the console.
      </p>
      <p>
        <Ui>Create and set up</Ui> and <Ui>Show and renew passwords</Ui> hand passwords to whoever holds the key. With
        the password of a database or of a Redis user one connects to PostgreSQL or Redis directly, and reads, changes
        and deletes that data there. Neither the other rights nor the switches stop that. A Redis user can be made for
        the keys of any project, so with <Ui>Create and set up</Ui> for Redis a key reaches all of them.
      </p>
      <H2>What no key can do</H2>
      <ul>
        <li>Open the terminal, because that is a shell with all rights.</li>
        <li>Make or delete keys, because a key could then give itself more rights.</li>
        <li>Turn a switch in Settings on or off, because the switches are there to stop it.</li>
        <li>
          Change your password or the second step at sign-in, or connect and disconnect the domain, because that could
          lock you out.
        </li>
        <li>Make, download, restore or delete a backup, because it holds every password of this server.</li>
        <li>Choose when backups are made, because they are your way back.</li>
        <li>
          Install an extension, turn one on or off, or restart PostgreSQL, because that is done with full rights on this
          server. A key with <Ui>Read</Ui> for PostgreSQL can see the list.
        </li>
        <li>Cancel a query or end a connection, because that stops the work of a website in the middle.</li>
        <li>Choose who is told when something is wrong, because a key could then see to it that you hear nothing.</li>
        <li>Open pgAdmin or Redis Insight, because they know no limits of their own.</li>
      </ul>
      <H2>When a key ends</H2>
      <p>
        A key says <Ui>Ends soon</Ui> in its last 14 days. After its last day it is refused, and stays in the list as{" "}
        <Ui>Expired</Ui> for 30 days. Make a new key and put it in the place of the old one. The new key can have the
        same name.
      </p>
      <p>All keys also end when you change your Redgres password, or set a new one on the server.</p>
      <H2>If a key leaked</H2>
      <ol>
        <li>
          Delete it under <Ui>API and MCP</Ui>. It stops working at once, and you need no password for that.
        </li>
        <li>
          If you cannot open the console, or do not know which key it was, set a new owner password on the server. That
          ends every key.
        </li>
        <li>
          Open <DocLink to="audit" />. The actor is <Ui>API key</Ui> with its name. You see each change, each password
          it was shown, and the first use from each address, up to 20 in a day. An entry{" "}
          <Ui>Use an API key from many addresses</Ui> means that there were more, which one computer never has. What it
          only read is not listed.
        </li>
        <li>
          Rotate the passwords it saw or made. See <DocLink to="credentials" at="If a password leaked" />.
        </li>
        <li>If its settings also held a service token, delete that token in Cloudflare and make another.</li>
      </ol>
      <Cmd id="owner-reset" />
    </>
  );
}

export function ApiAssistants() {
  return (
    <>
      <Lead>
        An AI assistant on your computer, such as Claude Code, Cursor or Codex, can look after this server for you. It
        connects through MCP, a common way to give assistants tools.
      </Lead>
      <H2>What you need</H2>
      <ul>
        <li>
          A key. See <DocLink to="api-keys" at="Make a key" />.
        </li>
        <li>An assistant that connects to MCP servers over HTTP and can send headers with each request.</li>
        <li>
          A way to the server: your domain, or an SSH connection. The page <Ui>API and MCP</Ui> has the settings for
          both.
        </li>
      </ul>
      <p>
        An assistant on a web site, which can only connect by signing in with OAuth, cannot use Redgres. On your
        computer the same assistant often can.
      </p>
      <H2>Connect it</H2>
      <p>
        Open <Ui>API and MCP</Ui>, choose the way and the assistant under <Ui>Connect</Ui>, and follow the steps. Then
        ask it: Is my Redgres server healthy?
      </p>
      <p>
        Assistants and scripts on one computer take the key from the same place. Giving that computer another key
        replaces the one before for all of them.
      </p>
      <H2>Through the domain</H2>
      <p>
        Cloudflare Access stands before the console and asks people to sign in. A program cannot do that. It shows a
        service token instead, a pair of values that you make in Cloudflare. The service token only opens the door. What
        the assistant may do is decided by the key. The door leads to the sign-in page of the console too, so keep the
        token like a password, and make one for each computer.
      </p>
      <H2>Through SSH</H2>
      <p>
        This command runs on your own computer, with the address of your server for <code>SERVER</code>. It brings the
        console to port 8790 of your computer, encrypted. It can ask whether you trust the server, and for its password.
        Then it prints nothing more, and must stay open while the assistant works.
      </p>
      <Example title="Open the SSH connection">ssh -N -L 8790:127.0.0.1:8790 root@SERVER</Example>
      <H2>What to be careful about</H2>
      <ul>
        <li>
          What the assistant reads goes to the company that runs it: rows, values, log lines. Do not give Read for data
          that must not leave your hands.
        </li>
        <li>
          A row or a log line can hold text that a stranger wrote, and that text can try to give the assistant orders. A
          key that can only read limits what comes of it.
        </li>
        <li>Let the assistant ask you before it changes something. Most do, unless you turn that off.</li>
        <li>
          Leave the switches in <Ui>Settings</Ui> off, and turn one on only for the work at hand.
        </li>
      </ul>
      <H2>If it does not connect</H2>
      <Terms>
        <Term name="It cannot reach the address">
          Through SSH: is the connection still open? Through the domain: does the console open in your browser?
        </Term>
        <Term name="It gets a sign-in page, or code 302 or 403 without a message of Redgres">
          Cloudflare Access did not accept the service token. Look at the policy: its action must be Service Auth, and
          it must belong to the application of this console.
        </Term>
        <Term name="Code 401">
          The key is wrong, expired or deleted. Often the assistant was started before the key was stored: close it, and
          the editor or terminal it runs in, and open them again.
        </Term>
        <Term name="A tool is missing">
          The assistant sees only the tools its key may use. Make a key that may do more.
        </Term>
        <Term name="A change is refused">
          Read the message. It names the switch in <Ui>Settings</Ui> that is off.
        </Term>
        <Term name="Code 429">Too many requests. A key may send 240 in a minute. Wait a minute.</Term>
      </Terms>
    </>
  );
}

export function ApiScripts() {
  return (
    <>
      <Lead>A script calls the same API that this console uses. It sends the key in a header, and gets JSON back.</Lead>
      <H2>The first call</H2>
      <p>
        Keep the key in an environment variable, not in the script. These examples run on your own computer while an SSH
        connection to the server is open. On your domain, use its address and add the two headers of the service token.
        The page <Ui>API and MCP</Ui> shows both ways under <Ui>A script with curl</Ui>.
      </p>
      <Example title="The state of the services, on macOS or Linux">{curl("unix", "ssh", local, firstCall)}</Example>
      <Example title="The same in PowerShell on Windows">{curl("windows", "ssh", local, firstCall)}</Example>
      <p>
        PowerShell on Windows damages letters such as ü in what it sends, unless it is told not to. The examples of the
        Reference that send something therefore begin with a line for that.
      </p>
      <H2>Find a call</H2>
      <p>
        The <Ui>Reference</Ui> on the page <Ui>API and MCP</Ui> lists every call: what it does, the right it needs, its
        fields, and an example. <Ui>Save the OpenAPI file</Ui> gives you the same as a file that many programs can read.
      </p>
      <H2>Read the answer</H2>
      <Terms>
        <Term name="200 or 201">It worked.</Term>
        <Term name="400 or 422">Something in the request is wrong. The message says what.</Term>
        <Term name="401">The key is missing, wrong, expired or deleted.</Term>
        <Term name="403">The key may not do this, or a switch in Settings is off.</Term>
        <Term name="409">
          Something changed in the meantime, or the name is taken. Read again before you repeat it.
        </Term>
        <Term name="429">Too many requests. The header Retry-After says how many seconds to wait.</Term>
        <Term name="503">PostgreSQL or Redis does not answer.</Term>
      </Terms>
      <p>
        Every answer has a <code>request_id</code>. The same number stands in the log of the console, see{" "}
        <DocLink to="audit" at="Find the reason of a failure" />.
      </p>
      <H2>Tasks that take longer</H2>
      <p>
        Copying a database answers at once with the id of an operation. Ask <code>/api/v1/operations/ID</code> every few
        seconds, with that id for <code>ID</code>, until it says succeeded, failed or indeterminate.
      </p>
      <H2>Keep the key safe</H2>
      <ul>
        <li>Never put a key into an address, a script or a repository.</li>
        <li>
          Never send your own Redgres password together with a key. Redgres refuses such a request, so that the password
          does not end up in a script.
        </li>
        <li>Give each script its own key, with only what it needs.</li>
      </ul>
    </>
  );
}
