-- All results must be zero before applying migration 014.
SELECT 'duplicate_function_keys' AS check_name, COUNT(*) AS blocking_rows
FROM (SELECT function_key FROM tblLubanWorkflowFunction GROUP BY function_key HAVING COUNT(*) > 1) AS duplicate_functions;

SELECT 'legacy_mcp_credentials' AS check_name, COUNT(*) AS blocking_rows
FROM tblLubanMCPConnection WHERE credential_ref <> '' OR credential_context <> '';

SELECT 'legacy_tool_bindings' AS check_name, COUNT(*) AS blocking_rows
FROM tblLubanTool WHERE kind = 'mcp' OR connection_ref <> '';

SELECT 'trace_pointer_mismatch' AS check_name, COUNT(*) AS blocking_rows
FROM tblLubanTaskRun
WHERE last_trace_id <> COALESCE(
  JSON_UNQUOTE(JSON_EXTRACT(trace_ids, CONCAT('$[', GREATEST(COALESCE(JSON_LENGTH(trace_ids), 0) - 1, 0), ']'))), '');
