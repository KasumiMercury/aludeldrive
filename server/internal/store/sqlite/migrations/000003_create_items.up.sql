CREATE TABLE items (
  id             BLOB NOT NULL,
  space_id       BLOB NOT NULL,
  parent_id      BLOB,
  name           VARCHAR(255) NOT NULL,
  name_key       VARCHAR(255),
  original_name  VARCHAR(255),
  kind           SMALLINT NOT NULL,
  content_hash   BLOB,
  size           BIGINT,
  mtime          BIGINT,
  rev            BIGINT NOT NULL,
  content_rev    BIGINT,
  created_at     BIGINT NOT NULL,
  deleted_at     BIGINT,
  PRIMARY KEY (id),
  UNIQUE (space_id, parent_id, name_key),
  FOREIGN KEY (space_id) REFERENCES spaces (id)
);

CREATE INDEX items_rev ON items (space_id, rev);
