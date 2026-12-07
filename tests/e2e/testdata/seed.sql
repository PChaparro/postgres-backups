INSERT INTO app.customers (id, email, full_name, status, created_at, updated_at) VALUES
    ('11111111-1111-4111-8111-111111111111', 'alice@example.test', 'Alice Johnson', 'active', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
    ('22222222-2222-4222-8222-222222222222', 'bob@example.test', 'Bob Smith', 'active', '2026-01-06T09:00:00Z', '2026-01-06T09:00:00Z'),
    ('33333333-3333-4333-8333-333333333333', 'carol@example.test', 'Carol Diaz', 'inactive', '2026-01-07T09:00:00Z', '2026-01-07T09:00:00Z'),
    ('44444444-4444-4444-8444-444444444444', 'dave@example.test', 'Dave Brown', 'blocked', '2026-01-08T09:00:00Z', '2026-01-08T09:00:00Z'),
    ('55555555-5555-4555-8555-555555555555', 'eve@example.test', 'Eve Miller', 'active', '2026-01-09T09:00:00Z', '2026-01-09T09:00:00Z');

INSERT INTO app.products (sku, name, price_cents, active, attributes) VALUES
    ('SKU-1001', 'Starter Plan', 1999, true, '{"tier":"starter","billing":"monthly"}'::jsonb),
    ('SKU-1002', 'Pro Plan', 4999, true, '{"tier":"pro","billing":"monthly"}'::jsonb),
    ('SKU-1003', 'Team Plan', 9999, true, '{"tier":"team","seats":5}'::jsonb),
    ('SKU-2001', 'Extra Seat', 999, true, '{"type":"addon"}'::jsonb),
    ('SKU-3001', 'Onboarding', 24999, false, '{"type":"service"}'::jsonb),
    ('SKU-4001', 'Support Pack', 7999, true, '{"type":"support","hours":10}'::jsonb);

INSERT INTO app.orders (id, customer_id, status, total_cents, ordered_at, updated_at, notes) VALUES
    ('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa', '11111111-1111-4111-8111-111111111111', 'paid', 11997, '2026-02-01T10:00:00Z', '2026-02-01T10:05:00Z', 'First paid order'),
    ('bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb', '22222222-2222-4222-8222-222222222222', 'pending', 10998, '2026-02-02T11:00:00Z', '2026-02-02T11:00:00Z', NULL),
    ('cccccccc-cccc-4ccc-8ccc-cccccccccccc', '55555555-5555-4555-8555-555555555555', 'cancelled', 12998, '2026-02-03T12:00:00Z', '2026-02-03T12:30:00Z', 'Customer cancelled'),
    ('dddddddd-dddd-4ddd-8ddd-dddddddddddd', '44444444-4444-4444-8444-444444444444', 'shipped', 9997, '2026-02-04T13:00:00Z', '2026-02-04T15:00:00Z', 'Legacy order');

INSERT INTO app.order_items (order_id, product_id, quantity, unit_price_cents) VALUES
    ('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa', 1, 1, 1999),
    ('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa', 2, 2, 4999),
    ('bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb', 3, 1, 9999),
    ('bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb', 4, 1, 999),
    ('cccccccc-cccc-4ccc-8ccc-cccccccccccc', 2, 1, 4999),
    ('cccccccc-cccc-4ccc-8ccc-cccccccccccc', 6, 1, 7999),
    ('dddddddd-dddd-4ddd-8ddd-dddddddddddd', 4, 2, 999),
    ('dddddddd-dddd-4ddd-8ddd-dddddddddddd', 6, 1, 7999);

INSERT INTO app.payments (id, order_id, provider, provider_ref, amount_cents, status, paid_at) VALUES
    ('a1111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa', 'stripe', 'pi_e2e_paid_001', 11997, 'captured', '2026-02-01T10:05:00Z'),
    ('b2222222-2222-4222-8222-222222222222', 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb', 'stripe', 'pi_e2e_pending_002', 10998, 'authorized', NULL),
    ('c3333333-3333-4333-8333-333333333333', 'cccccccc-cccc-4ccc-8ccc-cccccccccccc', 'adyen', 'pi_e2e_failed_003', 12998, 'failed', NULL),
    ('d4444444-4444-4444-8444-444444444444', 'dddddddd-dddd-4ddd-8ddd-dddddddddddd', 'stripe', 'pi_e2e_refunded_004', 9997, 'refunded', '2026-02-04T15:10:00Z');

INSERT INTO app.audit_log (entity_type, entity_id, action, payload, created_at) VALUES
    ('customer', '11111111-1111-4111-8111-111111111111', 'customer.created', '{"source":"seed","email":"alice@example.test"}'::jsonb, '2026-01-05T09:00:00Z'),
    ('customer', '22222222-2222-4222-8222-222222222222', 'customer.created', '{"source":"seed","email":"bob@example.test"}'::jsonb, '2026-01-06T09:00:00Z'),
    ('customer', '33333333-3333-4333-8333-333333333333', 'customer.created', '{"source":"seed","email":"carol@example.test"}'::jsonb, '2026-01-07T09:00:00Z'),
    ('customer', '44444444-4444-4444-8444-444444444444', 'customer.created', '{"source":"seed","email":"dave@example.test"}'::jsonb, '2026-01-08T09:00:00Z'),
    ('customer', '55555555-5555-4555-8555-555555555555', 'customer.created', '{"source":"seed","email":"eve@example.test"}'::jsonb, '2026-01-09T09:00:00Z'),
    ('order', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa', 'order.created', '{"source":"seed","total_cents":11997}'::jsonb, '2026-02-01T10:00:00Z'),
    ('order', 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb', 'order.created', '{"source":"seed","total_cents":10998}'::jsonb, '2026-02-02T11:00:00Z'),
    ('order', 'cccccccc-cccc-4ccc-8ccc-cccccccccccc', 'order.created', '{"source":"seed","total_cents":12998}'::jsonb, '2026-02-03T12:00:00Z'),
    ('order', 'dddddddd-dddd-4ddd-8ddd-dddddddddddd', 'order.created', '{"source":"seed","total_cents":9997}'::jsonb, '2026-02-04T13:00:00Z'),
    ('payment', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa', 'payment.captured', '{"source":"seed","provider":"stripe"}'::jsonb, '2026-02-01T10:05:00Z'),
    ('payment', 'cccccccc-cccc-4ccc-8ccc-cccccccccccc', 'payment.failed', '{"source":"seed","provider":"adyen"}'::jsonb, '2026-02-03T12:15:00Z'),
    ('order', 'dddddddd-dddd-4ddd-8ddd-dddddddddddd', 'order.shipped', '{"source":"seed","carrier":"example"}'::jsonb, '2026-02-04T15:00:00Z');

INSERT INTO public.schema_migrations (version, applied_at) VALUES
    (1, '2025-12-01T00:00:00Z'),
    (2, '2026-01-01T00:00:00Z');
