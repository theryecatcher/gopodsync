# Using gopodsync

gopodsync keeps your podcast apps in step. Subscribe on your phone and the
podcast shows up on your tablet; stop an episode halfway in the car and
continue from the same spot at your desk. This page walks through getting an
account, adding podcasts and connecting your apps.

Two things sync between apps.

* subscriptions, added and removed
* episode actions, which are plays with their position, downloads, deletions
  and episodes marked new

Your apps still download episodes straight from each podcast's server.

## Get an account

Open the server's address in a browser. The front page offers **Login**, and
**Create account** when registration is open.

### With a password

**Create account** asks for a username, a password of 8 to 72 characters and
the number shown as a captcha. Usernames have at least two characters, start
with a letter, digit or underscore, and may also contain hyphens. They cannot
contain two underscores in a row or be `current`. When registration is closed, ask
whoever runs the server to create your account.

### With your organisation's sign in

When the server is linked to a sign in provider, the login page shows a
**Sign in with** button with the provider's name. The first time you use it,
gopodsync creates your account, named after your username at the provider.
The name is on the home page after **Logged in as**. If someone already has
that name, yours gets a number, such as `alice-2`.

An account created this way has no password. Your apps sign in with an
[app password](#app-passwords) or through the browser.

To use the provider with an account you made with a password, log in with
the password, open **Devices and app passwords** and choose **Link**. From
then on the sign in button logs you into that account. **Unlink** undoes it.
An account without a password cannot be unlinked, since the provider is its
only way in, and nobody can unlink while the server has password login turned
off.

## The home page

After logging in you see

* **Sync URL**, the address to enter in your apps, with a copy button
* **Subscriptions**, **Devices and app passwords** and **Stats**
* **gPodder desktop username**, needed only for the gPodder desktop app

## Add podcasts

Any of these works, and every app picks up the change on its next sync.

* **In your app.** Subscribe as usual. The app uploads the subscription.
* **In the web UI.** Open **Subscriptions**, paste the podcast's RSS feed URL
  under **Subscribe to a new podcast** and choose **Subscribe**.
* **From another app or service.** Export an OPML file there, then on
  **Subscriptions** choose **OPML** under **Import**, pick the file and choose
  **Import**. Importing the same file again adds nothing new.

gopodsync fetches each new podcast right away, so its title, artwork and
episodes appear in the web UI within a few seconds. Until the fetch finishes
the podcast is listed by its feed URL. Later, a feed is checked again after
one of your apps reports downloading an episode of it, on the next scheduled
run. If you only stream, new episodes may show up in the web UI late; your
apps check the feeds themselves and are not affected. **Refresh** on a
podcast's page fetches it right away.

Click a podcast to see its episodes and how far you got in each. **Play**
plays an episode in the browser; the position syncs to your apps like any
other player. **Refresh** fetches the feed again for new episodes. **List sync
actions** shows every action your apps reported for the podcast.

To unsubscribe, choose **✕** next to the podcast on **Subscriptions**. That
removes it from every app. Removing it in one app removes it from the apps
that sync with it.

## Connect an app

Every app needs the sync URL from the home page, your username, and a
password. Use an [app password](#app-passwords) instead of your account
password where you can.

| App | How to connect |
|---|---|
| AntennaPod, gpodder.net | In the synchronization settings choose gpodder.net, enter the sync URL as the server, then your username and password. Pick an existing device or create one for this phone. |
| AntennaPod, Nextcloud | Choose Nextcloud and enter the sync URL. AntennaPod opens the browser, where you log in and choose **Allow**. No password to type. |
| Kasts | In the sync settings choose gpodder.net or Nextcloud, enter the sync URL, your username and an app password. |
| gPodder desktop | On the home page choose **Enable gPodder username**. In gPodder's preferences enter the sync URL as the server, the secret username shown, and any password. |
| Other apps | Look for gpodder.net or Nextcloud gPodder Sync, sometimes called a custom server. Use an app password. |

After the first sync, the app's subscriptions and yours are merged in most
apps. Apps show
up under **Devices** with the time they last synced.

### Nextcloud login in the browser

With the Nextcloud option, the app opens a login page in your browser. Log in
there, with your password or the sign in button. gopodsync then always asks
whether to **Allow** the app access to your account. Only allow it when you
started the login yourself, in your own app. The app then receives its own
app password, listed under **App passwords** as `NextCloud` and the date.

## Use several apps

Each app, or each app on each device, is a device in gopodsync. In
gpodder.net mode you name the device when you connect. Apps in Nextcloud mode
cannot name one and all use your oldest device, which is created as `default`
when you have none yet. If that oldest device is a phone in gpodder.net mode,
they share it with that phone, and deleting it moves them to the next oldest.

New devices join your sync group, so they start with all your subscriptions
and every change reaches the other devices in the group. That suits most
people. The **Sync** column on **Devices** shows each device's group.

* **Stop sync** takes a device out of its group. Its subscriptions are then
  its own, for example to keep work podcasts off the family tablet. Changes in
  the web UI still go to every device.
* **Sync with all** puts all your devices into one group again, also ones you
  took out earlier. They then share the union of their subscriptions.

Positions and other episode actions always reach every device, grouped or
not, so you can continue an episode anywhere.

**Rename** gives a device a friendlier name. **✕** deletes a device you no
longer use; its listening history stays. An app that syncs again with a
deleted device id creates it anew.

## App passwords

Give every app its own password. You can then see when each app last synced
and revoke one lost phone without changing your password everywhere.

1. Open **Devices and app passwords**.
2. Under **App passwords**, enter a name such as `Pixel AntennaPod` and choose
   **Create**.
3. Copy the password into the app. It is shown only once.

**✕** next to an app password revokes it; the app then fails to sync until you
give it a new one.

## Back up your data

On **Subscriptions**, **OPML** downloads your subscription list for any
podcast app. **Export everything** downloads a file with your devices,
subscriptions and every episode action, which **Import** on any gopodsync
server loads again.

## Statistics

**Stats** shows your subscriptions, completed episodes, listening time per
month, the podcasts you play most, and which device reported what.

## When something does not sync

* **The app says the login failed.** Check the server address against the sync
  URL on the home page, including any path. gopodsync cannot reset a
  forgotten password yet, so keep it in a password manager. An app password works only for
  the account that created it. After 10 failed attempts in a minute the
  server refuses that username from your address for a while.
* **A podcast shows only its URL.** The feed could not be fetched yet or is
  not a valid feed. Open the podcast to see whether episodes appeared; the
  server tries again later.
* **A device does not get new subscriptions.** On **Devices**, check whether it
  is in the same group as the others, and choose **Sync with all** if not.
