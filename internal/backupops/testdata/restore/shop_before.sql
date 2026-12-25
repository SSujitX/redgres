-- What somebody made by hand in the same database, as the superuser.
CREATE EXTENSION pg_stat_statements; CREATE EXTENSION postgres_fdw;
CREATE SCHEMA ext AUTHORIZATION app_shop; CREATE EXTENSION pageinspect SCHEMA ext;
GRANT EXECUTE ON FUNCTION public.pg_stat_statements_reset(oid,oid,bigint,boolean) TO app_shop;
GRANT USAGE ON FOREIGN DATA WRAPPER postgres_fdw TO app_shop;
ALTER DATABASE shop SET app.min = '0';
