-- +goose Up
-- ePay wants an order number of 6 to 15 digits, unique in its last 6 too.
-- The start is random because the public test terminal is shared.
create sequence payment_invoices;
select setval('payment_invoices', 100000000 + floor(random() * 800000000)::bigint);

alter table payments
    -- fake: credited by POST /dev/payments/{id}/succeed, no money behind it
    add column provider text not null default 'fake' check (provider in ('fake', 'halyk')),
    add column invoice bigint unique,
    add column charge_id text, -- the provider's operation, needed to refund it
    add column next_check timestamptz, -- when to ask the provider again; null: don't
    add column note text not null default '', -- why it needs the operator
    drop constraint payments_status_check,
    add constraint payments_status_check check (status in ('pending', 'succeeded', 'failed', 'review'));
create index on payments (next_check) where next_check is not null;

alter table refunds
    add column attempts int not null default 0,
    add column next_try timestamptz not null default now(),
    add column note text not null default '';

-- +goose Down
alter table refunds drop column attempts, drop column next_try, drop column note;
update payments set status = 'failed' where status = 'review';
alter table payments
    drop column provider, drop column invoice, drop column charge_id, drop column next_check, drop column note,
    drop constraint payments_status_check,
    add constraint payments_status_check check (status in ('pending', 'succeeded', 'failed'));
drop sequence payment_invoices;
