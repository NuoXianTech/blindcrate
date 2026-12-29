ALTER TABLE venues
    ALTER COLUMN requirements SET DEFAULT '{"op":"and","children":[]}'::jsonb,
    ADD CONSTRAINT chk_venues_requirements CHECK (
        jsonb_typeof(requirements) = 'object' AND
        ((requirements ? 'op') <> (requirements ? 'fact')) AND
        NOT (requirements ?| ARRAY['root','version'])
    );

ALTER TABLE shop_items
    ALTER COLUMN requirements SET DEFAULT '{"op":"and","children":[]}'::jsonb,
    ADD CONSTRAINT chk_shop_items_requirements CHECK (
        jsonb_typeof(requirements) = 'object' AND
        ((requirements ? 'op') <> (requirements ? 'fact')) AND
        NOT (requirements ?| ARRAY['root','version'])
    );

ALTER TABLE missions
    ALTER COLUMN requirements SET DEFAULT '{"op":"and","children":[]}'::jsonb,
    ADD CONSTRAINT chk_missions_requirements CHECK (
        jsonb_typeof(requirements) = 'object' AND
        ((requirements ? 'op') <> (requirements ? 'fact')) AND
        NOT (requirements ?| ARRAY['root','version'])
    );

ALTER TABLE mail_broadcasts
    ALTER COLUMN requirements SET DEFAULT '{"op":"and","children":[]}'::jsonb,
    ADD CONSTRAINT chk_mail_broadcasts_requirements CHECK (
        jsonb_typeof(requirements) = 'object' AND
        ((requirements ? 'op') <> (requirements ? 'fact')) AND
        NOT (requirements ?| ARRAY['root','version'])
    );

ALTER TABLE redeem_batches
    ALTER COLUMN requirements SET DEFAULT '{"op":"and","children":[]}'::jsonb,
    ADD CONSTRAINT chk_redeem_batches_requirements CHECK (
        jsonb_typeof(requirements) = 'object' AND
        ((requirements ? 'op') <> (requirements ? 'fact')) AND
        NOT (requirements ?| ARRAY['root','version'])
    );
