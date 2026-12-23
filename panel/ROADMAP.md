# Roadmap

What comes next. Order within a section is the planned order; nothing here is a promise of a
date.

## 1.0.0-rc.1

The release candidate: the feature set of 1.0.0 is complete, and what remains until 1.0.0 is
fixes. For you this means:

- **Your data is safe.** Off-site backups of the hosted panels and the vendor's database, with a
  tested recovery: a complete loss is restored with the last change before it, within seconds.
  A hosted panel keeps streaming even while the vendor is unavailable, and comes back with its
  settings, lines and history.
- **Updates come from the release channel.** The panel offers new versions and installs them on
  the owner's click (or automatically at night, with a backup first); the Main server and the
  load balancers follow in the right order. New panels start on the *stable* channel; *beta*
  stays a choice.
- **The whole path is proven on real servers** before 1.0.0: a new panel, the Main server set up
  over SSH, load balancers, the VOD library, updates, payments and the free trial.
- **Security review** of the panel, the apps, the VPN pool and the installers; what it finds is
  fixed before 1.0.0.
- **A clear menu**: Restream suspects and Incidents have their own pages under Monitor, the
  server settings live on Servers, and every link in notifications leads to the right page.

## 1.0.0

- Fixes from the release candidate only.
- Beta parts (MAG portal, VOD library, VPN in the app, incident management) leave beta as they
  are proven.

## 1.0.1

- **A vendor that survives a server** ("phase 1"): a second server in another data centre, the
  vendor database replicated to it live, the panels' files kept in step, Cloudflare switching
  over within minutes.
- **Several panel servers** ("phase 2"): the panels spread over more servers, the vendor
  chooses where a panel runs and can move it; the vendor itself on two servers with a
  replicated database.
- **Dedicated panel server for Enterprise**: a server of its own for one customer's panel, as a
  paid add-on (at most 25 € a month).
- **Hot standby**: a second main server that takes over (hidden until there is a hosted
  version).
- Edge signatures: refuse the old v1 once every streaming server sends v2.
- App configuration signed with Ed25519 instead of a shared key.
- Inbox for panels as a paid add-on.
- IPTVOS mail: whether a message is transactional or marketing is decided by the vendor from
  its content as well, not only by what the panel says.

## Later

- **Reseller teams**: several logins per reseller account with their own rights.
- **AI assistant for tickets** (suggested answers, line diagnosis).
- E-mail address verification service (catch-all detection) for newsletters.
- Fingerprint for library titles (movies and series).
- More languages.
