-- +goose Up
-- Players waiting for a place in a full game. A place left after confirmation
-- is theirs first and opens to everyone at open_at.
create table waitlist (
    room_id uuid not null references rooms,
    player_id uuid not null references players,
    created_at timestamptz not null default now(),
    primary key (room_id, player_id)
);
create index on waitlist (player_id);

alter table places add column open_at timestamptz;

-- +goose Down
alter table places drop column open_at;
drop table waitlist;
