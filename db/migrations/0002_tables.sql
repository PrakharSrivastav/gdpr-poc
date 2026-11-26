-- Comment format on a personal column: subject=<whose data>;retention=<n>d|m|y

CREATE TABLE customer (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name       not_personal_text NOT NULL,   -- a company name
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE contact_person (
  id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  customer_id    bigint NOT NULL REFERENCES customer(id),
  full_name      personal_name NOT NULL,
  email          personal_email,
  phone          personal_phone,
  notes          personal_free_text,
  -- Plain columns on purpose: 0003 turns them into domains.
  legacy_comment text,
  legacy_phone   text,
  created_at     timestamptz NOT NULL DEFAULT now()
);
COMMENT ON COLUMN contact_person.full_name IS 'subject=contact;retention=24m';
COMMENT ON COLUMN contact_person.email     IS 'subject=contact;retention=24m';
COMMENT ON COLUMN contact_person.phone     IS 'subject=contact;retention=24m';
COMMENT ON COLUMN contact_person.notes     IS 'subject=contact;retention=12m';

CREATE TABLE technician (
  id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  employee_code   not_personal_text NOT NULL,
  full_name       personal_name NOT NULL,
  email           personal_email,
  home_address    personal_address,
  national_id_enc personal_national_id_encrypted,
  skills          not_personal_json,
  created_at      timestamptz NOT NULL DEFAULT now()
);
COMMENT ON COLUMN technician.full_name       IS 'subject=technician;retention=5y';
COMMENT ON COLUMN technician.email           IS 'subject=technician;retention=5y';
COMMENT ON COLUMN technician.home_address    IS 'subject=technician;retention=5y';
COMMENT ON COLUMN technician.national_id_enc IS 'subject=technician;retention=5y';

CREATE TABLE work_order (
  id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  customer_id       bigint NOT NULL REFERENCES customer(id),
  contact_person_id bigint REFERENCES contact_person(id),
  technician_id     bigint REFERENCES technician(id),
  title             not_personal_text NOT NULL,
  status            not_personal_text NOT NULL DEFAULT 'open',
  access_notes      personal_free_text,
  extra             personal_json,
  created_by        personal_actor_ref NOT NULL,
  created_at        timestamptz NOT NULL DEFAULT now()
);
COMMENT ON COLUMN work_order.access_notes IS 'subject=contact;retention=12m';
COMMENT ON COLUMN work_order.extra        IS 'subject=contact;retention=12m';
COMMENT ON COLUMN work_order.created_by   IS 'subject=user;retention=36m';

-- Invented sample data. Old created_at values let the retention demo find rows.
INSERT INTO customer (name) VALUES ('Northwind Pumps Ltd'), ('Harbour Cooling Co');

INSERT INTO contact_person (customer_id, full_name, email, phone, notes, legacy_comment, legacy_phone, created_at) VALUES
  (1, 'Alex Example', 'alex.example@example.invalid', '+00 555 0101', 'Prefers morning calls', 'Gate code is on the fence', '+00 555 0111', now() - interval '40 months'),
  (1, 'Robin Sample', 'robin.sample@example.invalid', '+00 555 0102', NULL,                     'Dog in the yard',          '+00 555 0112', now() - interval '10 months'),
  (2, 'Sam Placeholder', 'sam.placeholder@example.invalid', NULL,     'Call before arrival',   NULL,                       NULL,          now());

INSERT INTO technician (employee_code, full_name, email, home_address, national_id_enc, skills, created_at) VALUES
  ('T-001', 'Jo Testperson', 'jo.testperson@example.invalid', '1 Fictional Road, Nowhere', convert_to('FAKE-ID-0001', 'UTF8'), '["pumps","cooling"]', now() - interval '70 months'),
  ('T-002', 'Kim Fakename',  'kim.fakename@example.invalid',  '2 Imaginary Lane, Nowhere', convert_to('FAKE-ID-0002', 'UTF8'), '["electrical"]',       now());

INSERT INTO work_order (customer_id, contact_person_id, technician_id, title, access_notes, extra, created_by, created_at) VALUES
  (1, 1, 1, 'Replace pump seal',   'Ask Alex at the gate', '{"callback":"+00 555 0101"}', 9001, now() - interval '14 months'),
  (2, 3, 2, 'Service cooling unit', NULL,                  NULL,                          9002, now());
