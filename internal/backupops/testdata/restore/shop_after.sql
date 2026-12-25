-- What needs more rights than a project has, as the superuser after shop.sql.
CREATE FUNCTION public.on_ddl() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN NULL; END $$;
CREATE EVENT TRIGGER et ON ddl_command_end EXECUTE FUNCTION public.on_ddl();
CREATE PUBLICATION pub_all FOR ALL TABLES;
CREATE PUBLICATION pub_schema FOR TABLES IN SCHEMA sales;
CREATE SUBSCRIPTION sub1 CONNECTION 'host=127.0.0.1 dbname=nowhere' PUBLICATION x WITH (connect = false, slot_name = NONE);
CREATE FUNCTION public.cfun(text) RETURNS text LANGUAGE internal IMMUTABLE STRICT AS 'upper';
CREATE FUNCTION public.leak(int,int) RETURNS boolean LANGUAGE internal IMMUTABLE LEAKPROOF AS 'int4eq';
CREATE TABLE public.by_postgres (id int, t text); INSERT INTO public.by_postgres VALUES (1,'pg');
GRANT SELECT ON public.by_postgres TO app_shop;
ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA public GRANT ALL ON TABLES TO app_shop;
CREATE TABLE sales.by_readonly (id int); ALTER TABLE sales.by_readonly OWNER TO shop_readonly;
SET ROLE shop_readonly; GRANT SELECT ON sales.orders TO shop_reporting; RESET ROLE;
ALTER DATABASE shop SET search_path = 'public', 'sales'; ALTER DATABASE shop SET log_min_duration_statement = '1h';
ALTER ROLE app_shop IN DATABASE shop SET work_mem = '8MB'; ALTER ROLE shop_readonly IN DATABASE shop SET statement_timeout = '30s';
ALTER DATABASE shop CONNECTION LIMIT 50; ALTER DATABASE shop IS_TEMPLATE true;
GRANT CONNECT ON DATABASE shop TO shop_reporting; GRANT TEMPORARY ON DATABASE shop TO shop_readonly WITH GRANT OPTION;
COMMENT ON DATABASE shop IS 'the "shop" of O''Hara';
