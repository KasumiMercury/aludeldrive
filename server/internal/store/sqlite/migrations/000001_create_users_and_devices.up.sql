CREATE TABLE users (
  id          BLOB NOT NULL,
  name        TEXT NOT NULL,
  created_at  BIGINT NOT NULL,
  PRIMARY KEY (id)
);

CREATE TABLE identities (
  issuer         VARCHAR(255) NOT NULL,
  subject        VARCHAR(255) NOT NULL,
  user_id        BLOB NOT NULL,
  provider_id    VARCHAR(64) NOT NULL,
  display        VARCHAR(255),
  linked_at      BIGINT NOT NULL,
  last_login_at  BIGINT,
  PRIMARY KEY (issuer, subject),
  FOREIGN KEY (user_id) REFERENCES users (id)
);

CREATE TABLE devices (
  id                  BLOB NOT NULL,
  user_id             BLOB NOT NULL,
  name                VARCHAR(255) NOT NULL,
  refresh_token_hash  BLOB NOT NULL,
  created_at          BIGINT NOT NULL,
  last_used_at        BIGINT NOT NULL,
  revoked_at          BIGINT,
  PRIMARY KEY (id),
  FOREIGN KEY (user_id) REFERENCES users (id)
);

CREATE TABLE access_tokens (
  token_hash  BLOB NOT NULL,
  device_id   BLOB NOT NULL,
  expires_at  BIGINT NOT NULL,
  PRIMARY KEY (token_hash),
  FOREIGN KEY (device_id) REFERENCES devices (id)
);
