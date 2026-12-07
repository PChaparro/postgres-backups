DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'app_readonly') THEN
        CREATE ROLE app_readonly NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'app_writer') THEN
        CREATE ROLE app_writer NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'e2e_app') THEN
        CREATE ROLE e2e_app LOGIN PASSWORD 'e2e_app_password';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'e2e_reader') THEN
        CREATE ROLE e2e_reader LOGIN PASSWORD 'e2e_reader_password';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'e2e_restricted') THEN
        CREATE ROLE e2e_restricted LOGIN PASSWORD 'e2e_restricted_password';
    END IF;
END
$$;

ALTER ROLE e2e_app WITH LOGIN PASSWORD 'e2e_app_password';
ALTER ROLE e2e_reader WITH LOGIN PASSWORD 'e2e_reader_password';
ALTER ROLE e2e_restricted WITH LOGIN PASSWORD 'e2e_restricted_password';

GRANT app_writer TO e2e_app;
GRANT app_readonly TO e2e_reader;
