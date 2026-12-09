--
-- PostgreSQL database dump
--

-- A made-up dump in the layout of the past product: PostgreSQL 17 with
-- TimescaleDB. Every account, code, and value is made up.

SET statement_timeout = 0;
SET client_encoding = 'UTF8';
SELECT pg_catalog.set_config('search_path', '', false);

CREATE EXTENSION IF NOT EXISTS timescaledb WITH SCHEMA public;

SET default_tablespace = '';

--
-- Name: asset_history; Type: TABLE; Schema: public; Owner: finance
--

CREATE TABLE public.asset_history (
    "time" timestamp with time zone NOT NULL,
    account text NOT NULL,
    code text NOT NULL,
    quantity double precision,
    note text
);

--
-- Name: _hyper_1_1_chunk; Type: TABLE; Schema: _timescaledb_internal; Owner: finance
--

CREATE TABLE _timescaledb_internal._hyper_1_1_chunk (
    CONSTRAINT constraint_1 CHECK ((("time" >= '2024-01-04 00:00:00+00'::timestamp with time zone) AND ("time" < '2024-01-11 00:00:00+00'::timestamp with time zone)))
)
INHERITS (public.asset_history);

--
-- Name: asset_prices; Type: TABLE; Schema: public; Owner: finance
--

CREATE TABLE public.asset_prices (
    "time" timestamp with time zone NOT NULL,
    symbol text NOT NULL,
    price double precision NOT NULL,
    source text
);

--
-- Name: _hyper_2_2_chunk; Type: TABLE; Schema: _timescaledb_internal; Owner: finance
--

CREATE TABLE _timescaledb_internal._hyper_2_2_chunk (
    CONSTRAINT constraint_2 CHECK ((("time" >= '2024-01-04 00:00:00+00'::timestamp with time zone) AND ("time" < '2024-01-11 00:00:00+00'::timestamp with time zone)))
)
INHERITS (public.asset_prices);

--
-- Name: portfolio_snapshots; Type: TABLE; Schema: public; Owner: finance
--

CREATE TABLE public.portfolio_snapshots (
    snapshot_date date NOT NULL,
    total_value double precision NOT NULL,
    asset_allocation_json jsonb,
    region_allocation_json jsonb,
    crypto_allocation_json jsonb,
    stock_allocation_json jsonb
);

--
-- Name: cash_flow_inputs; Type: TABLE; Schema: public; Owner: finance
--

CREATE TABLE public.cash_flow_inputs (
    id integer NOT NULL,
    amount double precision NOT NULL,
    note text
);

--
-- Data for Name: hypertable; Type: TABLE DATA; Schema: _timescaledb_catalog; Owner: finance
--

COPY _timescaledb_catalog.hypertable (id, schema_name, table_name, associated_schema_name, associated_table_prefix, num_dimensions) FROM stdin;
1	public	asset_history	_timescaledb_internal	_hyper_1	1
2	public	asset_prices	_timescaledb_internal	_hyper_2	1
\.

--
-- Data for Name: _hyper_1_1_chunk; Type: TABLE DATA; Schema: _timescaledb_internal; Owner: finance
--

COPY _timescaledb_internal._hyper_1_1_chunk ("time", account, code, quantity, note) FROM stdin;
2024-01-05 14:59:00+00	Example Bank	EXAMPLE-FUND	12.5	\N
2024-01-05 15:00:00+00	Example Exchange	XCOIN	0.1	tab\there
2024-01-06 03:00:00+00	Example Bank	EXAMPLE-FUND	13	back\\slash
2024-01-07 03:00:00+00	Example Exchange	XCOIN	\N	line\nbreak
\.

--
-- Data for Name: _hyper_2_2_chunk; Type: TABLE DATA; Schema: _timescaledb_internal; Owner: finance
--

COPY _timescaledb_internal._hyper_2_2_chunk ("time", symbol, price, source) FROM stdin;
2024-01-05 15:00:00+00	EXAMPLE-FUND	10234	fixed
2024-01-05 15:00:00+00	XCOIN	1234567.89	proxy_YCOIN
2024-01-05 15:00:00+00	USD	145.25	yfinance
2024-01-05 15:00:00+00	JPY	1	fixed
2024-01-05 15:00:00+00	YCOIN	2345678	binance_jpy
2024-01-05 15:00:00+00	ZCOIN	3456.5	binance_btc_derived
2024-01-04 15:00:00+00	YCOIN	2300000	binance
2024-01-05 15:00:00.5+09	EXAMPLE-ETF	45678.9	yfinance
2024-01-05 15:00:00+05:30	EXAMPLE-STOCK	0.30000000000000004	yfinance_usd_calc
\.

--
-- Data for Name: asset_history; Type: TABLE DATA; Schema: public; Owner: finance
--

COPY public.asset_history ("time", account, code, quantity, note) FROM stdin;
2023-12-28 03:00:00+00	Example Bank	EXAMPLE-FUND	10	first
\.

--
-- Data for Name: asset_prices; Type: TABLE DATA; Schema: public; Owner: finance
--

COPY public.asset_prices ("time", symbol, price, source) FROM stdin;
\.

--
-- Data for Name: cash_flow_inputs; Type: TABLE DATA; Schema: public; Owner: finance
--

COPY public.cash_flow_inputs (id, amount, note) FROM stdin;
1	50000	made-up
\.

--
-- Data for Name: portfolio_snapshots; Type: TABLE DATA; Schema: public; Owner: finance
--

COPY public.portfolio_snapshots (snapshot_date, total_value, asset_allocation_json, region_allocation_json, crypto_allocation_json, stock_allocation_json) FROM stdin;
2024-01-07	1000000	{"fund": 0.6, "crypto": 0.4}	\N	\N	\N
\.

--
-- PostgreSQL database dump complete
--

