-- +goose Up
-- Who to call about a business that signed itself up on kettik business.
alter table businesses add column contact_name text not null default '',
                       add column phone text not null default '';

-- +goose Down
alter table businesses drop column contact_name, drop column phone;
