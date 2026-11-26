-- name: InsertContactPerson :one
INSERT INTO contact_person (customer_id, full_name, email_enc, phone_enc, notes)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, customer_id, full_name, notes, legacy_comment, created_at, email_enc, phone_enc, legacy_phone_enc;

-- name: GetContactPerson :one
SELECT id, customer_id, full_name, notes, legacy_comment, created_at, email_enc, phone_enc, legacy_phone_enc
FROM contact_person WHERE id = $1;

-- name: GetTechnician :one
SELECT id, employee_code, full_name, national_id_enc, skills, created_at, email_enc, home_address_enc
FROM technician WHERE id = $1;

-- name: GetWorkOrder :one
SELECT id, customer_id, contact_person_id, technician_id, title, status, access_notes, extra, created_by, created_at
FROM work_order WHERE id = $1;

-- name: InsertTechnician :one
INSERT INTO technician (employee_code, full_name, email_enc, home_address_enc, national_id_enc, skills)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, employee_code, full_name, national_id_enc, skills, created_at, email_enc, home_address_enc;
