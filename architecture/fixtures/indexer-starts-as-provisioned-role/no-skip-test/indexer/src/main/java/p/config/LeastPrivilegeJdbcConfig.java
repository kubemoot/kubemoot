static final Pattern P = Pattern.compile("^\\s*CREATE\\s+(?:EXTENSION|SCHEMA)\\s+IF\\s+NOT\\s+EXISTS\\s+" + ID + "\\s*;?\\s*$");
boolean b = P.matcher(sql).matches();
