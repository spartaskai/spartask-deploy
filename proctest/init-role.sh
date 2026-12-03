#!/bin/sh
set -eu

psql -v ON_ERROR_STOP=1 \
     --username "$POSTGRES_USER" \
     --dbname "postgres" \
     --set=runner_pw="$PROCTEST_DB_PASSWORD" <<-'EOSQL'
SELECT format(
    'CREATE ROLE proctest_runner LOGIN NOSUPERUSER NOCREATEROLE NOINHERIT NOREPLICATION CREATEDB PASSWORD %L',
    :'runner_pw'
) \gexec

CREATE DATABASE spartask_proctest OWNER proctest_runner;
ALTER ROLE postgres NOLOGIN;
EOSQL
