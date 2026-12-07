CREATE SCHEMA app;

CREATE TYPE app.customer_status AS ENUM ('active', 'inactive', 'blocked');
CREATE TYPE app.order_status AS ENUM ('pending', 'paid', 'shipped', 'cancelled');
CREATE TYPE app.payment_status AS ENUM ('authorized', 'captured', 'refunded', 'failed');

CREATE TABLE app.customers (
    id uuid PRIMARY KEY,
    email text NOT NULL UNIQUE,
    full_name text NOT NULL,
    status app.customer_status NOT NULL DEFAULT 'active',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE app.products (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sku text NOT NULL UNIQUE,
    name text NOT NULL,
    price_cents integer NOT NULL CHECK (price_cents >= 0),
    active boolean NOT NULL DEFAULT true,
    attributes jsonb NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX products_active_idx ON app.products (id) WHERE active;

CREATE TABLE app.orders (
    id uuid PRIMARY KEY,
    customer_id uuid NOT NULL REFERENCES app.customers (id) ON DELETE RESTRICT,
    status app.order_status NOT NULL DEFAULT 'pending',
    total_cents integer NOT NULL CHECK (total_cents >= 0),
    ordered_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    notes text
);

CREATE INDEX orders_customer_ordered_idx ON app.orders (customer_id, ordered_at DESC);

CREATE TABLE app.order_items (
    order_id uuid NOT NULL REFERENCES app.orders (id) ON DELETE CASCADE,
    product_id bigint NOT NULL REFERENCES app.products (id) ON DELETE RESTRICT,
    quantity integer NOT NULL CHECK (quantity > 0),
    unit_price_cents integer NOT NULL CHECK (unit_price_cents >= 0),
    PRIMARY KEY (order_id, product_id)
);

CREATE TABLE app.payments (
    id uuid PRIMARY KEY,
    order_id uuid NOT NULL REFERENCES app.orders (id) ON DELETE CASCADE,
    provider text NOT NULL,
    provider_ref text NOT NULL UNIQUE,
    amount_cents integer NOT NULL CHECK (amount_cents >= 0),
    status app.payment_status NOT NULL,
    paid_at timestamptz
);

CREATE TABLE app.audit_log (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    entity_type text NOT NULL,
    entity_id uuid NOT NULL,
    action text NOT NULL,
    payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX audit_log_payload_idx ON app.audit_log USING gin (payload);

CREATE TABLE public.schema_migrations (
    version bigint PRIMARY KEY,
    applied_at timestamptz NOT NULL DEFAULT now()
);

CREATE FUNCTION app.touch_updated_at() RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END
$$;

CREATE TRIGGER customers_touch_updated_at
BEFORE UPDATE ON app.customers
FOR EACH ROW
EXECUTE FUNCTION app.touch_updated_at();

CREATE TRIGGER orders_touch_updated_at
BEFORE UPDATE ON app.orders
FOR EACH ROW
EXECUTE FUNCTION app.touch_updated_at();

CREATE VIEW app.order_summary AS
SELECT
    o.id AS order_id,
    o.customer_id,
    c.email AS customer_email,
    o.status,
    o.total_cents,
    count(i.product_id) AS item_count,
    o.ordered_at
FROM app.orders AS o
JOIN app.customers AS c ON c.id = o.customer_id
LEFT JOIN app.order_items AS i ON i.order_id = o.id
GROUP BY o.id, o.customer_id, c.email, o.status, o.total_cents, o.ordered_at;

COMMENT ON TABLE app.customers IS 'Customer accounts used by the example application.';
COMMENT ON TABLE app.products IS 'Catalog products with flexible JSON attributes.';
COMMENT ON TABLE app.orders IS 'Customer orders and their current lifecycle state.';
COMMENT ON TABLE app.order_items IS 'Products included in each order.';
COMMENT ON TABLE app.payments IS 'Payment attempts associated with orders.';
COMMENT ON TABLE app.audit_log IS 'Append-only application audit events.';
COMMENT ON VIEW app.order_summary IS 'Order totals with customer and item counts.';

GRANT USAGE ON SCHEMA app TO app_readonly, app_writer;
GRANT SELECT ON ALL TABLES IN SCHEMA app TO app_readonly;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA app TO app_writer;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA app TO app_writer;
GRANT SELECT ON app.order_summary TO app_readonly;

ALTER DEFAULT PRIVILEGES FOR ROLE e2e_source IN SCHEMA app
    GRANT SELECT ON TABLES TO app_readonly;
ALTER DEFAULT PRIVILEGES FOR ROLE e2e_source IN SCHEMA app
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO app_writer;
ALTER DEFAULT PRIVILEGES FOR ROLE e2e_source IN SCHEMA app
    GRANT USAGE, SELECT ON SEQUENCES TO app_writer;
