CREATE TABLE spaces (
  id             BLOB NOT NULL,
  name           TEXT NOT NULL,
  root_item_id   BLOB NOT NULL,
  rev            BIGINT NOT NULL,
  min_cursor     BIGINT NOT NULL,
  windows_names  SMALLINT NOT NULL,
  created_at     BIGINT NOT NULL,
  PRIMARY KEY (id)
);

CREATE TABLE space_members (
  space_id  BLOB NOT NULL,
  user_id   BLOB NOT NULL,
  role      SMALLINT NOT NULL,
  PRIMARY KEY (space_id, user_id),
  FOREIGN KEY (space_id) REFERENCES spaces (id),
  FOREIGN KEY (user_id) REFERENCES users (id)
);
