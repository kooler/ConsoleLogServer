-- users: add role
ALTER TABLE users
    ADD COLUMN role ENUM('owner','member') NOT NULL DEFAULT 'member';

-- mark first user you already have as owner (one-time)
-- UPDATE users SET role='owner' WHERE id=...;

-- org invites
CREATE TABLE org_invites (
                             id           BIGINT PRIMARY KEY AUTO_INCREMENT,
                             org_id       BIGINT NOT NULL,
                             email        VARCHAR(320) NOT NULL,
                             token        VARCHAR(64)  NOT NULL UNIQUE,
                             invited_by   BIGINT       NOT NULL,
                             created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
                             accepted_at  TIMESTAMP NULL,
                             revoked_at   TIMESTAMP NULL,
                             note         VARCHAR(255),
                             FOREIGN KEY (org_id) REFERENCES orgs(id),
                             FOREIGN KEY (invited_by) REFERENCES users(id)
);

CREATE INDEX idx_invites_org_email ON org_invites(org_id, email);