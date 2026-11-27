-- Invented field-service app. A column note is "subject=<whose data>" for a personal column
-- and "personal=no" for a text or JSON column without personal data.
-- There is no user table: the user lives in a separate store outside this database.
-- The who-did-it columns start with mixed content on purpose, as in a system that grew over time.

CREATE TABLE tenant (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name       text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE contact_person (
  id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tenant_id      bigint NOT NULL REFERENCES tenant (id),
  full_name      personal_text NOT NULL,
  email          personal_text,
  phone          personal_text,
  notes          personal_text,
  legacy_comment varchar(200),
  legacy_phone   varchar(100),
  created_by     personal_actor NOT NULL,
  updated_by     personal_actor,
  created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE technician (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tenant_id     bigint NOT NULL REFERENCES tenant (id),
  employee_code text NOT NULL,
  full_name     personal_text NOT NULL,
  email         personal_text,
  home_address  personal_text,
  national_id   personal_text,
  skills        jsonb,
  created_by    personal_actor NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE work_order (
  id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tenant_id         bigint NOT NULL REFERENCES tenant (id),
  contact_person_id bigint NOT NULL REFERENCES contact_person (id),
  technician_id     bigint REFERENCES technician (id),
  title             text NOT NULL,
  status            text NOT NULL,
  access_notes      personal_text,
  extra             personal_json,
  created_by        personal_actor NOT NULL,
  closed_by         personal_actor,
  performed_by      personal_text, -- typed by a person: may name someone who is no user
  closed_at         timestamptz,
  created_at        timestamptz NOT NULL DEFAULT now()
);

COMMENT ON COLUMN tenant.name                      IS 'personal=no';
COMMENT ON COLUMN technician.employee_code         IS 'personal=no';
COMMENT ON COLUMN technician.skills                IS 'personal=no';
COMMENT ON COLUMN work_order.title                 IS 'personal=no';
COMMENT ON COLUMN work_order.status                IS 'personal=no';

COMMENT ON COLUMN contact_person.full_name         IS 'subject=contact';
COMMENT ON COLUMN contact_person.email             IS 'subject=contact';
COMMENT ON COLUMN contact_person.phone             IS 'subject=contact';
COMMENT ON COLUMN contact_person.notes             IS 'subject=contact';
COMMENT ON COLUMN contact_person.created_by        IS 'subject=user';
COMMENT ON COLUMN contact_person.updated_by        IS 'subject=user';

COMMENT ON COLUMN technician.full_name             IS 'subject=technician';
COMMENT ON COLUMN technician.email                 IS 'subject=technician';
COMMENT ON COLUMN technician.home_address          IS 'subject=technician';
COMMENT ON COLUMN technician.national_id           IS 'subject=technician';
COMMENT ON COLUMN technician.created_by            IS 'subject=user';

COMMENT ON COLUMN work_order.access_notes          IS 'subject=contact';
COMMENT ON COLUMN work_order.extra                 IS 'subject=contact';
COMMENT ON COLUMN work_order.created_by            IS 'subject=user';
COMMENT ON COLUMN work_order.closed_by             IS 'subject=user';
COMMENT ON COLUMN work_order.performed_by          IS 'subject=technician';

INSERT INTO tenant (name) VALUES ('Northwind Field Services'), ('Harbor Climate Repair');

INSERT INTO contact_person (tenant_id, full_name, email, phone, notes, legacy_comment, legacy_phone, created_by, updated_by) VALUES
  (1, 'Alex Sample',      'alex.sample@example.invalid',   '+00 555 0101', 'Prefers calls before 10:00', 'Gate code is in the mailbox', '555 0101', 'dana.dispatcher@example.invalid', NULL),
  (1, 'Robin Placeholder','robin.placeholder@example.invalid','+00 555 0102', NULL,                         'Dog in the yard',             '555 0102', 'noor.planner@example.invalid',     'dana.dispatcher@example.invalid'),
  (2, 'Sam Fictional',    'sam.fictional@example.invalid', '+00 555 0103', 'Send the invoice by e-mail',  NULL,                          NULL,       'system',                           'apikey:7');

INSERT INTO technician (tenant_id, employee_code, full_name, email, home_address, national_id, skills, created_by) VALUES
  (1, 'T-001', 'Jo Testperson',  'jo.testperson@example.invalid', '1 Example Street, Testville', '000000-00001', '["heat pump","electrical"]', 'dana.dispatcher@example.invalid'),
  (2, 'T-002', 'Kim Dummy',      'kim.dummy@example.invalid',     '2 Sample Road, Testville',    '000000-00002', '["ventilation"]',             'left.company@example.invalid');

INSERT INTO work_order (tenant_id, contact_person_id, technician_id, title, status, access_notes, extra, created_by, closed_by, performed_by, closed_at) VALUES
  (1, 1, 1, 'Service heat pump',        'closed', 'Ring the bell twice',   '{"callback":"alex.sample@example.invalid"}', 'dana.dispatcher@example.invalid', 'noor.planner@example.invalid', 'Jo Testperson',                 now()),
  (1, 2, 1, 'Replace thermostat',       'open',   NULL,                    NULL,                                          'noor.planner@example.invalid',     NULL,                           NULL,                            NULL),
  (2, 3, 2, 'Inspect ventilation duct', 'closed', 'Use the side entrance', '{"floor":2}',                                 'apikey:7',                         'left.company@example.invalid', 'helper.person@example.invalid', now()),
  (2, 3, 2, 'Annual filter change',     'open',   NULL,                    NULL,                                          'system',                           NULL,                           NULL,                            NULL);
