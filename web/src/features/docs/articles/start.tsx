import { Cmd, DocLink, Example, H2, Lead, On, Term, Terms, Ui } from "../articleParts";

export function WhatRedgresDoes() {
  return (
    <>
      <Lead>
        Redgres looks after one PostgreSQL server and one Redis on one Linux server. You use it in the browser, and your
        applications go on talking to PostgreSQL and Redis directly.
      </Lead>
      <H2>The parts of the server</H2>
      <Terms>
        <Term name="Redgres">
          This console. It shows and changes databases, users, rows and keys. If it stops, your applications notice
          nothing.
        </Term>
        <Term name="PostgreSQL">Holds your project databases. Each database has its own user and password.</Term>
        <Term name="PgBouncer">
          Stands in front of PostgreSQL and shares a few connections among many short requests. This is called pooling.
        </Term>
        <Term name="Redis">Fast storage for caches, sessions and queues. It runs in a Docker container.</Term>
        <Term name="pgAdmin and Redis Insight">
          Two larger tools for work that goes beyond this console. They run in containers too.
        </Term>
        <Term name="Cloudflare Tunnel">
          Brings the console, pgAdmin and Redis Insight to your domain. It opens a connection from the server to
          Cloudflare, so no port has to be open for them.
        </Term>
      </Terms>
      <H2>How they are connected</H2>
      <p>
        You open the console on your domain. Cloudflare asks who you are, the tunnel passes the request to Redgres, and
        Redgres asks for your Redgres password. Redgres then talks to PostgreSQL and Redis on the same machine.
      </p>
      <p>
        An application does not go through Redgres. It connects to PostgreSQL, PgBouncer or Redis with the user and
        password you made for it here.
      </p>
      <H2>The ports</H2>
      <div className="doc-table-wrap">
        <table className="doc-table">
          <thead>
            <tr>
              <th scope="col">Port</th>
              <th scope="col">What answers</th>
              <th scope="col">From where</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <th scope="row">5432</th>
              <td>PostgreSQL, called direct</td>
              <td>This server, and the computers you let in</td>
            </tr>
            <tr>
              <th scope="row">6432</th>
              <td>PgBouncer, called pooled</td>
              <td>This server, and the computers you let in</td>
            </tr>
            <tr>
              <th scope="row">6380</th>
              <td>Redis</td>
              <td>This server only</td>
            </tr>
            <tr>
              <th scope="row">8790</th>
              <td>The console</td>
              <td>This server only. The tunnel and SSH lead to it</td>
            </tr>
            <tr>
              <th scope="row">8989</th>
              <td>The console until your domain works</td>
              <td>The address you installed from</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p>
        At first nobody is let in, also not after you connect a domain. You open PostgreSQL to other computers in the
        console: <DocLink to="postgres-connect" /> explains it. Redis stays on this server, and an application elsewhere
        reaches it through an SSH tunnel.
      </p>
      <H2>The versions</H2>
      <p>
        <Ui>Overview</Ui> shows which PostgreSQL and Redis you have. Updates correct them, but never move PostgreSQL to
        another major version, such as from 18 to 19, or Redis to another series, such as from 8.2 to 8.12. Their makers
        correct each one only for a time:
      </p>
      <div className="doc-table-wrap">
        <table className="doc-table">
          <thead>
            <tr>
              <th scope="col">Version</th>
              <th scope="col">Gets corrections until</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <th scope="row">PostgreSQL 19</th>
              <td>November 2031</td>
            </tr>
            <tr>
              <th scope="row">PostgreSQL 18</th>
              <td>November 2030</td>
            </tr>
            <tr>
              <th scope="row">PostgreSQL 17</th>
              <td>November 2029</td>
            </tr>
            <tr>
              <th scope="row">Redis 8.12</th>
              <td>No day is named yet. Normally six months after the next series comes out</td>
            </tr>
            <tr>
              <th scope="row">Redis 8.8</th>
              <td>29 January 2027. New servers are not offered it any more</td>
            </tr>
            <tr>
              <th scope="row">Redis 8.2</th>
              <td>1 September 2030</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p>
        The way to a newer one is a new server, on which you restore a backup of this one: <DocLink to="move-server" />.
        A new server gets PostgreSQL 19 and Redis 8.12, unless you choose an older one during the installation.
      </p>
      <H2>What Redgres does not do</H2>
      <ul>
        <li>It does not run SQL you type. Use pgAdmin or psql for that.</li>
        <li>It does not manage more than one server, or more than one owner.</li>
        <li>
          Its backups stay on this server until you give it a place for the copies, or download them. See{" "}
          <DocLink to="backups" />.
        </li>
      </ul>
      <p>
        If you installed the application alone, with <code>--app-only</code>, then PostgreSQL, PgBouncer and Redis show
        as <Ui>Not set up</Ui>.
      </p>
    </>
  );
}

export function FirstSteps() {
  return (
    <>
      <Lead>
        The installation ends with a link. With it you create your account here in the browser. Do these steps in this
        order; they take about half an hour.
      </Lead>
      <H2>Create your account</H2>
      <ol>
        <li>
          Open the link the installer printed. It looks like <code>http://ADDRESS:8989/setup#</code> with a long row of
          letters behind it. Copy all of it.
        </li>
        <li>
          Keep the user name <code>admin</code> or choose another, and choose a password of at least 15 characters. Let
          your password manager save it.
        </li>
        <li>
          Choose <Ui>Create account</Ui>. You are signed in at once.
        </li>
        <li>
          If you chose the terminal during the installation, go back to that window. It asks for your new password once.
        </li>
      </ol>
      <p>
        The link was shown once. It works for 30 minutes and for one account. Whoever has it can create the account, so
        do not send it to anybody.
      </p>
      <p>
        The address works only from the internet connection you installed from, and it closes for good when you sign in
        at your domain. If your domain does not go through a Cloudflare Tunnel, close it yourself in the last step of{" "}
        <Ui>Domain &amp; Network</Ui>. It is not encrypted, so a password you type or reveal there could be read on its
        way. Connect your domain soon.
      </p>
      <H2>If the link does not work</H2>
      <p>
        It was used already, or its 30 minutes are over. If you have an account, sign in. If not, make a new link on the
        server. The command also says how to reach the console when the setup address is closed.
      </p>
      <Cmd id="setup-link" />
      <p>
        If the command says that there is an account, but you do not know its password or did not create it, set a new
        password at once:{" "}
        <DocLink to="your-account" at="If you forgot the password">
          If you forgot the password
        </DocLink>
        .
      </p>
      <H2>If the address does not open</H2>
      <p>
        Your internet address may have changed since the installation. Or you have signed in at your domain, and the
        setup address is closed. Go in through SSH instead. This way always works, also later.
      </p>
      <Example title="On your own computer">ssh -L 8790:127.0.0.1:8790 root@SERVER</Example>
      <p>
        SERVER is the address of your server. Leave the window open and go to <code>http://127.0.0.1:8790</code> in
        Chrome, Edge or Firefox. Safari does not keep you signed in on this address. The link works here too: put{" "}
        <code>/setup#</code> and what follows it behind this address. If SSH cannot use port 8790 on your computer,{" "}
        <DocLink to="troubleshooting" /> has another line.
      </p>
      <H2>Check that everything runs</H2>
      <p>
        <Ui>Overview</Ui> shows Redgres in the middle and a line to each service. An unbroken line is good. If a service
        says <Ui>Unavailable</Ui>, read <DocLink to="services" />.
      </p>
      <H2>Connect your domain</H2>
      <p>
        With a domain the console is encrypted, stays reachable, and lets in only the people you name. Follow{" "}
        <DocLink to="connect-domain" />.
      </p>
      <H2>Create the first database</H2>
      <p>
        Open <Ui>Databases</Ui> and choose <Ui>Create database</Ui>. The ticket shows the password. Then read{" "}
        <DocLink to="postgres-connect" />.
      </p>
      <H2>Think of the day something breaks</H2>
      <ul>
        <li>
          Backups run by themselves, every day unless you choose other times, but they stay on this server. Let Redgres
          send each one to another place:{" "}
          <DocLink to="backups" at="Send each one away by itself">
            Send each one away by itself
          </DocLink>
          . Without such a place, download one every week.
        </li>
        <li>
          Let Redgres write to you when something goes wrong: <DocLink to="alerts" />.
        </li>
        <li>Change your password, now that your domain encrypts what you type.</li>
        <li>
          Turn on the terminal if you want to work on the server without SSH: <DocLink to="terminal" />.
        </li>
      </ul>
      <H2>Install on another server</H2>
      <p>
        One command installs everything: PostgreSQL, PgBouncer, Redis and this console. It asks which versions you want,
        shows how far it is, and ends with the link. If it stops halfway, run the same command again; it goes on where
        it was.
      </p>
      <Cmd id="install" />
      <p>
        On a server that has a PostgreSQL already it changes nothing and stops. There you can install the application
        alone.
      </p>
      <Cmd id="install-app" />
      <p>
        To bring the databases, users and passwords of this server along, see <DocLink to="move-server" />.
      </p>
    </>
  );
}

export function ConnectDomain() {
  return (
    <>
      <Lead>
        A domain gives the console an encrypted address that stays, and a sign-in by Cloudflare in front of it. The page{" "}
        <Ui>Domain &amp; Network</Ui> leads you through the steps.
      </Lead>
      <H2>What you need</H2>
      <ul>
        <li>
          A domain. The easy way needs its DNS at Cloudflare; a free Cloudflare account is enough. If the domain is new
          there, add it at Cloudflare first and enter the name servers that it shows you where you bought the domain.
          Cloudflare sends a mail when the domain is ready, mostly after some hours. Redgres cannot connect it before.
        </li>
        <li>
          Zero Trust in the same account, for the sign-in in front of the console. Open{" "}
          <code>one.dash.cloudflare.com</code> once, choose a team name and the Free plan. Cloudflare may ask for a way
          to pay, and this plan costs nothing.
        </li>
        <li>The full installation. An installation of the application alone has no tunnel and no certificates.</li>
      </ul>
      <H2>With Cloudflare</H2>
      <ol>
        <li>
          Open <Ui>Domain &amp; Network</Ui> and choose <Ui>Cloudflare</Ui>.
        </li>
        <li>
          Create an API token at Cloudflare with these rights: Account, Cloudflare Tunnel, Edit. Account, Access: Apps
          and Policies, Edit. Zone, Zone, Read. Zone, DNS, Edit. Under Zone Resources choose your domain. Paste it and
          choose <Ui>Store token</Ui>. Redgres asks Cloudflare whether it works.
        </li>
        <li>
          Name the addresses. Enter your domain as the zone and check the address of this server. Redgres suggests five
          names, listed below. Choose <Ui>Apply domain</Ui>.
        </li>
        <li>
          Say who may sign in. Enter up to 8 e-mail addresses and choose <Ui>Allow these people</Ui>. Until then
          Cloudflare lets in nobody.
        </li>
        <li>
          Choose <Ui>Issue TLS certificates</Ui>. It can take some minutes. From then on Redgres renews the certificate
          by itself.
        </li>
        <li>
          Open the new address of the console in another tab and sign in there. The setup address on port 8989 then
          closes by itself and never opens again. Go on in the new tab, because the old one stops working. If you
          created your account on port 8989, change your password now: there it was not encrypted.
        </li>
      </ol>
      <p>
        You can also close it by hand: choose <Ui>Close it now</Ui> in the last step and type the name of the console.
        Do that only if the new address works.
      </p>
      <H2>The five names</H2>
      <Terms>
        <Term name={<code>console.example.com</code>}>This console, through the tunnel.</Term>
        <Term name={<code>pgadmin.example.com</code>}>pgAdmin, through the tunnel.</Term>
        <Term name={<code>redis.example.com</code>}>Redis Insight, through the tunnel. This is not Redis itself.</Term>
        <Term name={<code>db.example.com</code>}>
          Points straight to this server, for PostgreSQL. Its certificate is put into PostgreSQL and PgBouncer.
        </Term>
        <Term name={<code>rs.example.com</code>}>
          Points straight to this server and is kept for Redis. In this version Redis does not use it yet.
        </Term>
      </Terms>
      <p>
        The names db and rs exist, but they do not open the ports of the databases. PostgreSQL answers other computers
        once you say so under{" "}
        <DocLink to="postgres-connect" at="Open access to other computers">
          Open access to other computers
        </DocLink>
        , and the connection URLs then name db. Redis answers on this server only.
      </p>
      <H2>With DNS elsewhere</H2>
      <p>
        Choose <Ui>Manual DNS</Ui>. Redgres then shows the records to add and does not touch any account. Add them where
        your domain is managed, choose <Ui>Verify public DNS</Ui>, put your own protected way in front of the console,
        and confirm with <Ui>Access configured manually</Ui>. If this way is not a Cloudflare tunnel, the setup address
        does not close by itself. Choose <Ui>Close it now</Ui> once you have signed in at the new address.
      </p>
      <p>
        To Redgres everybody who comes through a proxy of your own is one visitor. A stranger who guesses your password
        then makes you wait too. So let the proxy say who comes, and name the account it runs as in the settings file.
        For nginx these are two lines:
      </p>
      <Example title="In the settings of nginx, beside proxy_pass">
        proxy_set_header CF-Connecting-IP $remote_addr;
      </Example>
      <On system="debian">
        <Example title="In the settings of Redgres">REDGRES_PROXY_ACCOUNT=www-data</Example>
      </On>
      <On system="rhel">
        <Example title="In the settings of Redgres">REDGRES_PROXY_ACCOUNT=nginx</Example>
      </On>
      <p>
        Leave the second line out when PHP or another program of your websites runs under the same account. A website
        that somebody broke into could then pretend to be any visitor.
      </p>
      <Cmd id="files-env-edit" />
      <Cmd id="redgres-restart" />
      <H2>What Redgres looks after</H2>
      <p>
        The page shows how long the certificate is valid that the databases really use, whether Cloudflare still takes
        the token, and whether the sign-in of Cloudflare is still in front of the console. It checks this when you open
        it and once a day. When something is wrong, the page says what to do.
      </p>
      <Terms>
        <Term name="Get it again">
          Renews the certificate and brings it to PostgreSQL and PgBouncer. Connections that are open stay open.
        </Term>
        <Term name="Replace the token">
          For a token that has run out, or that somebody else may have seen. Redgres checks the new one at Cloudflare
          before the old one goes, then tries a renewal with it, without changing the certificate in use.
        </Term>
        <Term name="Everybody can reach the sign-in page">
          Cloudflare lets everybody through to the console, and only the sign-in of Redgres protects it. In Zero Trust
          look under Access at the application with the name of the console. It needs a rule that allows your e-mail
          address and nobody else. If the application is gone, disconnect the domain here and connect it again. A rule
          that lets in everybody after a sign-in at Cloudflare cannot be seen from here, so look there yourself after
          every change.
        </Term>
      </Terms>
      <p>
        When the tunnel goes down the console cannot tell you, because you reach it through the tunnel. Cloudflare can
        send you a mail: in its dashboard open <b>Notifications</b> and add a <b>Tunnel Health Alert</b>.
      </p>
      <H2>Check it</H2>
      <Cmd id="tunnel-status" />
      <Cmd id="domain-console-answer" />
      <Cmd id="certificate-postgres" />
      <H2>What can go wrong</H2>
      <Terms>
        <Term name="Replace existing Cloudflare entries">
          One of the names is in use already. Redgres lists them and changes nothing until you choose{" "}
          <Ui>Replace and apply</Ui>. What it replaces is gone, so look first what it was.
        </Term>
        <Term name="The domain does not use Cloudflare yet">
          Its name servers still belong to somebody else. Enter those that Redgres names where you bought the domain,
          and wait for the mail of Cloudflare.
        </Term>
        <Term name="This Cloudflare account has no Zero Trust yet">
          Open <code>one.dash.cloudflare.com</code>, choose a team name and the Free plan, then try again.
        </Term>
        <Term name="Let's Encrypt gives out no more certificates for now">
          Too many certificates were asked for these names. Wait until the time the button shows. Trying again earlier
          does not help.
        </Term>
        <Term name="Let's Encrypt did not find the DNS record">
          The record was not visible in time. Wait some minutes and choose the button again.
        </Term>
        <Term name="Cloudflare refused the token">
          It is wrong, deleted, has run out or lacks a right. Make a new one with the four rights above and choose{" "}
          <Ui>Replace the token</Ui>.
        </Term>
        <Term name="PostgreSQL or PgBouncer did not take the certificate">
          The old one stays in use. Redgres tries again every hour, and the log below says why it went wrong.
        </Term>
      </Terms>
      <Cmd id="logs-certificates" />
      <H2>Leave the domain</H2>
      <p>
        <Ui>Disconnect domain</Ui> deletes the tunnel, the DNS records and the sign-in rules Redgres made. The console
        is then reachable through SSH, as in{" "}
        <DocLink to="first-steps" at="If the address does not open">
          If the address does not open
        </DocLink>
        . If the setup address on port 8989 was still open, it stays open. Once it has closed, it does not come back.
      </p>
    </>
  );
}

export function UsingSearch() {
  return (
    <>
      <Lead>
        Search finds pages, project databases, Redis ACL users, these articles and server commands. It only opens
        things: it never empties, deletes, reveals or rotates anything, and it never shows a password.
      </Lead>
      <H2>Open search</H2>
      <p>
        Press <kbd>/</kbd> or <kbd>Ctrl</kbd> <kbd>K</kbd> (<kbd>⌘</kbd> <kbd>K</kbd> on a Mac) when you are not typing
        in a field, or use Search in the top bar. Move through the results with the arrow keys and open one with{" "}
        <kbd>Enter</kbd>. <kbd>Esc</kbd> closes it.
      </p>
      <H2>What it searches</H2>
      <Terms>
        <Term name="PostgreSQL databases">The project databases you can manage, asked from the server.</Term>
        <Term name="Redis ACL users">Users that are not protected, asked from the server.</Term>
        <Term name="Navigation">The pages of this console.</Term>
        <Term name="Documentation">
          Articles by title, subject and heading, and commands by title or text. A command opens on the page{" "}
          <DocLink to="commands" />.
        </Term>
      </Terms>
      <p>To find a row or a Redis key, use the search field above the rows or the keys.</p>
      <H2>If something is missing</H2>
      <p>
        When PostgreSQL or Redis does not answer, its group says so and the others still work. When there are more hits
        than it shows, type more letters. Do not paste passwords into Search.
      </p>
    </>
  );
}

export function YourAccount() {
  return (
    <>
      <Lead>
        Redgres has one owner. The user name is <code>admin</code>, if you did not choose another. The password opens
        the console, confirms everything that cannot be undone, and opens the terminal if you turned that on.
      </Lead>
      <H2>Sign in</H2>
      <p>
        On your domain Cloudflare asks first for your e-mail address, then Redgres asks for user name and password, and
        for a code if you turned on the second step. A session ends after 12 hours without use, and after 24 hours in
        any case.
      </p>
      <p>
        There is one session at a time. If you sign in on a second computer, the first one is signed out and says when
        that was and from which address. <Ui>Overview</Ui> names the last sign-in and how many attempts failed since. If
        one of these was not you, change your password and read <DocLink to="audit" />.
      </p>
      <p>
        When you typed your password more than 30 minutes ago, Redgres asks for it again before it shows or replaces a
        saved one. So nobody can copy your passwords who sits down at your open console.
      </p>
      <H2>The second step</H2>
      <p>
        With it the sign-in asks for a code from an app on your phone after your password. Somebody who learns your
        password cannot get in with it alone. It is off until you turn it on.
      </p>
      <ol>
        <li>
          Open <Ui>Settings</Ui> and choose <Ui>Turn on</Ui> beside <Ui>Second step at sign-in</Ui>. This works on your
          domain and through SSH, not on port 8989, where the key could be read on its way.
        </li>
        <li>
          Scan the picture with an authenticator app, such as Google Authenticator, Microsoft Authenticator or 2FAS.
          Most password managers can do it too. Then type the code that the app shows.
        </li>
        <li>
          Keep the ten recovery codes where you find them without your phone, on paper or in a password manager. They
          are shown only this once.
        </li>
      </ol>
      <p>
        API keys and assistants need no code. If you move to a new server, turn the second step on again there, because
        its key stays on the old one.
      </p>
      <H2>If your phone is gone</H2>
      <p>
        Type your password as always, then choose <Ui>Phone gone? Use a recovery code</Ui>. Each of the ten codes works
        once. In <Ui>Settings</Ui> turn the second step off with another one of them, and on again with your new phone.
      </p>
      <p>If the codes are gone too, root on the server turns the second step off. Your password stays the same.</p>
      <Cmd id="two-step-off" />
      <H2>If a code does not fit</H2>
      <p>
        A code works for about a minute and only once, so wait for the next one. If none fits, the clock of the phone or
        of the server is wrong. Let your phone set its time by itself, and look at the clock of the server.
      </p>
      <Cmd id="health-time" />
      <H2>Change the password</H2>
      <ol>
        <li>
          Open the menu with your name at the top right and choose <Ui>Change password</Ui>. The same button is on the
          page <Ui>Settings</Ui>, under <Ui>Your sign-in</Ui>.
        </li>
        <li>
          Enter the present password and a new one. It needs at least 15 characters and must not be your user name. A
          sentence of several words is easy to remember and strong.
        </li>
        <li>
          Sign in again. The change ends every session and every API key. The terminal, if it is on, asks for the new
          password too.
        </li>
      </ol>
      <H2>If you forgot the password</H2>
      <p>
        Nobody can show it to you, but root on the server can set a new one. Connect with SSH and run one of these
        commands. If you did not sign in as root, type <code>sudo -i</code> first
        <On system="debian">
          , or <code>su -</code> on a Debian without it
        </On>
        .
      </p>
      <Cmd id="owner-reset" />
      <Cmd id="owner-set" />
      <p>
        Your user name stays, and the command prints it. The second step stays on if you use it, so you need a code too.
        Your databases, users and settings stay as they are. The terminal, if it is on, gets the new password too.
      </p>
      <H2>If sign-in is locked</H2>
      <p>
        Five wrong attempts within 15 minutes lock the sign-in for up to 15 minutes. Wait until the countdown ends. The
        commands above work at any time.
      </p>
      <p>
        If the page says that somebody is trying many passwords, only places where you never signed in have to wait.
        Sign in from where you usually do, or through SSH, as in{" "}
        <DocLink to="first-steps" at="If the address does not open">
          If the address does not open
        </DocLink>
        .
      </p>
      <H2>The passwords you may meet</H2>
      <Terms>
        <Term name="Redgres password">
          Opens the console, confirms changes, and opens the <DocLink to="terminal" /> if you turned that on. You set it
          here.
        </Term>
        <Term name="API key">
          Lets a script or an assistant in, with the rights you chose. You make it under <Ui>API and MCP</Ui>. See{" "}
          <DocLink to="api-keys" />.
        </Term>
        <Term name="Password of a project user">
          For one database, used by an application. See <DocLink to="credentials" />.
        </Term>
        <Term name="Password of a Redis ACL user">
          For one application in Redis. It is saved as well. See <DocLink to="credentials" at="Redis passwords" />.
        </Term>
        <Term name="Linux password or SSH key">Opens the server itself. Redgres does not know it.</Term>
      </Terms>
    </>
  );
}
