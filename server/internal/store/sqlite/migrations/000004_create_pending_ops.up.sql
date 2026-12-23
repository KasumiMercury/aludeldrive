CREATE TABLE pending_ops (
  id          BLOB NOT NULL,
  space_id    BLOB NOT NULL,
  kind        SMALLINT NOT NULL,
  payload     TEXT NOT NULL,
  created_at  BIGINT NOT NULL,
  PRIMARY KEY (id)
);
