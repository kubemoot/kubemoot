static final Pattern P = Pattern.compile("^\\s*CREATE\\s+(EXTENSION|SCHEMA)\\s+IF\\s+NOT\\s+EXISTS\\b.*");
boolean b = P.matcher(sql).matches();
