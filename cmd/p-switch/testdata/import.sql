--
-- PostgreSQL database dump
--

-- A made-up dump in the layout of the past product for the subcommand
-- import. Every account, code, and value is made up.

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
-- Name: asset_prices; Type: TABLE; Schema: public; Owner: finance
--

CREATE TABLE public.asset_prices (
    "time" timestamp with time zone NOT NULL,
    symbol text NOT NULL,
    price double precision NOT NULL,
    source text
);

--
-- Name: portfolio_snapshots; Type: TABLE; Schema: public; Owner: finance
--

CREATE TABLE public.portfolio_snapshots (
    snapshot_date date NOT NULL,
    total_value double precision NOT NULL,
    asset_allocation_json jsonb
);

--
-- Data for Name: asset_history; Type: TABLE DATA; Schema: public; Owner: finance
--

COPY public.asset_history ("time", account, code, quantity, note) FROM stdin;
2024-01-05 03:00:00+00	Example Bank	AAA	10	\N
2024-01-05 03:00:00+00	Old Sample Broker	BBB	0.5	\N
2024-01-12 03:00:00+00	Example Bank	AAA	12	\N
\.

--
-- Data for Name: asset_prices; Type: TABLE DATA; Schema: public; Owner: finance
--

COPY public.asset_prices ("time", symbol, price, source) FROM stdin;
2024-01-05 03:00:00+00	AAA	1000	yfinance
2024-01-05 03:00:00+00	BBB	2000000	binance_jpy
2024-01-05 03:00:00+00	USD	150	yfinance
2024-01-05 03:00:00+00	JPY	1	fixed
2024-01-05 03:00:00+00	ZZZ	300	yfinance
2024-01-12 03:00:00+00	AAA	1100	yfinance
\.

--
-- Data for Name: portfolio_snapshots; Type: TABLE DATA; Schema: public; Owner: finance
--

COPY public.portfolio_snapshots (snapshot_date, total_value, asset_allocation_json) FROM stdin;
2024-01-05	1010000	\N
2024-01-12	1013000	\N
\.

--
-- PostgreSQL database dump complete
--
