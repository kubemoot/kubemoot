package vectorstore

const roleFlags = "LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION"
const grant = "GRANT CREATE ON DATABASE vectors TO %I"
