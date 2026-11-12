CREATE TABLE meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
) STRICT;

-- password is empty for accounts created by sign in with a provider.
CREATE TABLE users (
	id INTEGER PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	password TEXT NOT NULL,
	gpodder_token TEXT NULL,
	created INTEGER NOT NULL
) STRICT;

-- id is the SHA-256 of the cookie value.
CREATE TABLE sessions (
	id TEXT PRIMARY KEY,
	user INTEGER NULL REFERENCES users (id) ON DELETE CASCADE,
	kind TEXT NOT NULL CHECK (kind IN ('web', 'login_flow', 'api')),
	created INTEGER NOT NULL,
	expires INTEGER NOT NULL,
	data TEXT NOT NULL DEFAULT '{}'
) STRICT;

CREATE INDEX sessions_expires ON sessions (expires);
CREATE INDEX sessions_user ON sessions (user);

CREATE TABLE app_passwords (
	id INTEGER PRIMARY KEY,
	user INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	hash TEXT NOT NULL,
	created INTEGER NOT NULL,
	last_used INTEGER NULL
) STRICT;

CREATE INDEX app_passwords_user ON app_passwords (user);
CREATE UNIQUE INDEX app_passwords_hash ON app_passwords (hash);

-- An account at the OpenID Connect provider, linked to at most one user.
CREATE TABLE identities (
	issuer TEXT NOT NULL,
	subject TEXT NOT NULL,
	user INTEGER NOT NULL UNIQUE REFERENCES users (id) ON DELETE CASCADE,
	created INTEGER NOT NULL,
	PRIMARY KEY (issuer, subject)
) STRICT;

CREATE TABLE devices (
	id INTEGER PRIMARY KEY,
	user INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
	deviceid TEXT NOT NULL,
	caption TEXT NULL,
	type TEXT NULL,
	sync_group INTEGER NULL,
	created INTEGER NOT NULL,
	last_seen INTEGER NULL,
	UNIQUE (user, deviceid)
) STRICT;

CREATE TABLE feeds (
	id INTEGER PRIMARY KEY,
	url TEXT NOT NULL UNIQUE,
	guid TEXT NULL,
	title TEXT NULL,
	description TEXT NULL,
	website TEXT NULL,
	image_url TEXT NULL,
	language TEXT NULL,
	pubdate INTEGER NULL,
	etag TEXT NULL,
	last_modified TEXT NULL,
	last_fetch INTEGER NULL,
	last_error TEXT NULL
) STRICT;

CREATE TABLE episodes (
	id INTEGER PRIMARY KEY,
	feed INTEGER NOT NULL REFERENCES feeds (id) ON DELETE CASCADE,
	media_url TEXT NOT NULL,
	guid TEXT NULL,
	url TEXT NULL,
	title TEXT NULL,
	description TEXT NULL,
	image_url TEXT NULL,
	duration INTEGER NULL,
	pubdate INTEGER NULL,
	UNIQUE (feed, media_url)
) STRICT;

CREATE INDEX episodes_media_url ON episodes (media_url);
CREATE INDEX episodes_feed_pubdate ON episodes (feed, pubdate DESC);

-- User level record; deleted and changed summarize device_subscriptions.
-- Subscriptions are only ever soft deleted: removing a row would cascade to
-- its episode actions.
CREATE TABLE subscriptions (
	id INTEGER PRIMARY KEY,
	user INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
	url TEXT NOT NULL,
	feed INTEGER NULL REFERENCES feeds (id) ON DELETE SET NULL,
	deleted INTEGER NOT NULL DEFAULT 0 CHECK (deleted IN (0, 1)),
	changed INTEGER NOT NULL,
	UNIQUE (user, url)
) STRICT;

CREATE INDEX subscriptions_feed ON subscriptions (feed);
CREATE INDEX subscriptions_url ON subscriptions (url, deleted);

-- client_url is the URL as this device sent it when normalization changed it.
-- The device gets that spelling back, since clients that ignore update_urls
-- would otherwise subscribe twice.
CREATE TABLE device_subscriptions (
	device INTEGER NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
	subscription INTEGER NOT NULL REFERENCES subscriptions (id) ON DELETE CASCADE,
	deleted INTEGER NOT NULL DEFAULT 0 CHECK (deleted IN (0, 1)),
	changed INTEGER NOT NULL,
	client_url TEXT NULL,
	PRIMARY KEY (device, subscription)
) STRICT;

CREATE INDEX device_subscriptions_changed ON device_subscriptions (device, changed);
CREATE INDEX device_subscriptions_subscription ON device_subscriptions (subscription);

-- timestamp is when the action happened on the client, uploaded when the
-- server received it. since queries use uploaded.
CREATE TABLE episode_actions (
	id INTEGER PRIMARY KEY,
	user INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
	subscription INTEGER NOT NULL REFERENCES subscriptions (id) ON DELETE CASCADE,
	device INTEGER NULL REFERENCES devices (id) ON DELETE SET NULL,
	episode INTEGER NULL REFERENCES episodes (id) ON DELETE SET NULL,
	episode_url TEXT NOT NULL,
	action TEXT NOT NULL CHECK (action IN ('new', 'download', 'play', 'delete')),
	timestamp INTEGER NOT NULL,
	uploaded INTEGER NOT NULL,
	started INTEGER NULL,
	position INTEGER NULL,
	total INTEGER NULL,
	guid TEXT NULL,
	data TEXT NULL
) STRICT;

CREATE INDEX episode_actions_user_uploaded ON episode_actions (user, uploaded);
CREATE INDEX episode_actions_user_episode ON episode_actions (user, episode_url, timestamp);
CREATE INDEX episode_actions_episode_url ON episode_actions (episode_url);
CREATE INDEX episode_actions_subscription ON episode_actions (subscription, action, uploaded);
CREATE INDEX episode_actions_episode ON episode_actions (episode);
CREATE INDEX episode_actions_device ON episode_actions (device);
