-- Opaque, client-encrypted rows. No workspace membership grants access.
CREATE TABLE cully_ui_state (
 owner_subject text NOT NULL,
 bucket text NOT NULL,
 item text NOT NULL,
 payload text NOT NULL,
 seq bigint GENERATED ALWAYS AS IDENTITY,
 PRIMARY KEY(owner_subject,bucket,item)
);
CREATE INDEX cully_ui_order ON cully_ui_state(owner_subject,bucket,seq);
CREATE INDEX cully_ui_scan ON cully_ui_state(owner_subject,seq);
