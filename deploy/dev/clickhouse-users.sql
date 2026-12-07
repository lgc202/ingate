GRANT SELECT ON ingate.access_log_events TO ingate_reader;
GRANT SELECT ON ingate.access_log_minute_stats TO ingate_reader;
GRANT SELECT ON ingate.model_usage_minute_stats TO ingate_reader;
GRANT SELECT ON ingate.mcp_usage_minute_stats TO ingate_reader;

GRANT INSERT ON ingate.access_log_events TO ingate_writer;
