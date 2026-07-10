-- orgs
CREATE TABLE orgs (
                      id           BIGINT PRIMARY KEY AUTO_INCREMENT,
                      org_key      VARCHAR(64) NOT NULL UNIQUE, -- e.g. "org_acme" (used as Loki tenant id)
                      name         VARCHAR(255) NOT NULL,
                      created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- users
CREATE TABLE users (
                       id           BIGINT PRIMARY KEY AUTO_INCREMENT,
                       org_id       BIGINT NOT NULL,
                       email        VARCHAR(320) NOT NULL,
                       google_sub   VARCHAR(255) NOT NULL,       -- OIDC subject
                       name         VARCHAR(255),
                       created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
                       UNIQUE (google_sub),
                       UNIQUE (org_id, email),
                       FOREIGN KEY (org_id) REFERENCES orgs(id)
);

-- api_keys (write keys for ingest)
CREATE TABLE api_keys (
                          id             BIGINT PRIMARY KEY AUTO_INCREMENT,
                          org_id         BIGINT NOT NULL,
                          key_prefix     VARCHAR(16) NOT NULL,      -- public prefix e.g. "ak_live_9X2f"
                          key_hash       VARCHAR(128) NOT NULL,    -- Argon2id/bcrypt hash of the SECRET part
                          created_by     BIGINT,                    -- user who created
                          created_at     TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
                          revoked_at     TIMESTAMP NULL,
                          note           VARCHAR(255),
                          FOREIGN KEY (org_id) REFERENCES orgs(id)
);
CREATE INDEX idx_api_keys_org ON api_keys(org_id);