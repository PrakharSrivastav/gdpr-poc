#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
scripts/psql.sh postgres postgres -v ON_ERROR_STOP=1 -q < db/provision.sql
echo "provisioned: database gdpr_poc, schema field_service, roles poc_migrator and poc_app"
