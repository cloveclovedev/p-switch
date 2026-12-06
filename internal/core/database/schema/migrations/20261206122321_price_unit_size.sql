-- Modify "asset_definitions" table
ALTER TABLE "public"."asset_definitions" ADD CONSTRAINT "asset_definitions_price_unit_size_fixed" CHECK ((price_method <> 'fixed'::text) OR (price_unit_size = 1)), ADD CONSTRAINT "asset_definitions_price_unit_size_positive" CHECK (price_unit_size >= 1), ADD COLUMN "price_unit_size" integer NOT NULL DEFAULT 1;
