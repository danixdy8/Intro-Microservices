package com.microservices.auth;

import jakarta.annotation.PostConstruct;
import org.springframework.stereotype.Component;
import software.amazon.awssdk.regions.Region;
import software.amazon.awssdk.services.dynamodb.DynamoDbClient;
import software.amazon.awssdk.services.dynamodb.DynamoDbClientBuilder;
import software.amazon.awssdk.services.dynamodb.model.*;

import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.sql.*;
import java.time.Instant;
import java.time.ZoneOffset;
import java.time.format.DateTimeFormatter;
import java.util.*;

@Component
public class DatabaseInitializer {

    private static final DateTimeFormatter UTC_FMT =
        DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm:ss").withZone(ZoneOffset.UTC);

    private final String dbBackend;
    private final String dbPath;
    private final String awsRegion;
    private final String dynamoTable;
    private final String dynamoEndpoint;
    private DynamoDbClient dynamoClient;

    public DatabaseInitializer() {
        this.dbBackend = envOrDefault("DB_BACKEND", "sqlite").trim().toLowerCase();
        this.dbPath = envOrDefault("DB_PATH", "/data/auth.db");
        String regionEnv = System.getenv("AWS_REGION");
        if (regionEnv == null || regionEnv.isBlank()) {
            regionEnv = System.getenv("AWS_DEFAULT_REGION");
        }
        this.awsRegion = (regionEnv != null && !regionEnv.isBlank()) ? regionEnv.trim() : "us-east-1";
        this.dynamoTable = envOrDefault("DYNAMODB_TABLE", "auth_table");
        this.dynamoEndpoint = System.getenv("DYNAMODB_ENDPOINT");
    }

    private static String envOrDefault(String key, String fallback) {
        String val = System.getenv(key);
        return (val != null && !val.isBlank()) ? val : fallback;
    }

    public static String hashPassword(String raw) {
        try {
            MessageDigest digest = MessageDigest.getInstance("SHA-256");
            byte[] encoded = digest.digest(("auth_api_salt::" + raw).getBytes(StandardCharsets.UTF_8));
            return HexFormat.of().formatHex(encoded);
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException("SHA-256 no disponible", e);
        }
    }

    private static String utcNow() {
        return UTC_FMT.format(Instant.now());
    }

    public String getDbBackend() {
        return dbBackend;
    }

    public String getTargetDatabaseName() {
        return "dynamodb".equals(dbBackend) ? dynamoTable : dbPath;
    }

    public String getAwsRegion() {
        return "dynamodb".equals(dbBackend) ? awsRegion : "local";
    }

    private Connection getSqliteConnection() throws SQLException {
        return DriverManager.getConnection("jdbc:sqlite:" + dbPath);
    }

    @PostConstruct
    public void init() throws Exception {
        if ("dynamodb".equals(dbBackend)) {
            DynamoDbClientBuilder builder = DynamoDbClient.builder().region(Region.of(awsRegion));
            if (dynamoEndpoint != null && !dynamoEndpoint.isBlank()) {
                builder.endpointOverride(URI.create(dynamoEndpoint));
            }
            this.dynamoClient = builder.build();
            seedDynamoDefaultUsers();
            return;
        }

        Path parent = Path.of(dbPath).getParent();
        if (parent != null) {
            Files.createDirectories(parent);
        }

        try (Connection conn = getSqliteConnection(); Statement st = conn.createStatement()) {
            st.execute("""
                CREATE TABLE IF NOT EXISTS auth_credentials (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    username TEXT NOT NULL UNIQUE,
                    password_hash TEXT NOT NULL,
                    active INTEGER NOT NULL DEFAULT 1,
                    created_at TEXT NOT NULL DEFAULT (datetime('now'))
                )
            """);

            st.execute("""
                CREATE TABLE IF NOT EXISTS auth_sessions (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    username TEXT NOT NULL,
                    valid INTEGER NOT NULL,
                    token TEXT,
                    created_at TEXT NOT NULL DEFAULT (datetime('now'))
                )
            """);

            try (ResultSet rs = st.executeQuery("SELECT COUNT(*) FROM auth_credentials")) {
                if (rs.next() && rs.getInt(1) == 0) {
                    insertSqliteCredential(conn, "admin@example.com", hashPassword("admin123"));
                    insertSqliteCredential(conn, "user@example.com", hashPassword("user123"));
                }
            }
        }
    }

    private void insertSqliteCredential(Connection conn, String username, String passwordHash) throws SQLException {
        try (PreparedStatement ps = conn.prepareStatement(
            "INSERT INTO auth_credentials (username, password_hash) VALUES (?, ?)"
        )) {
            ps.setString(1, username);
            ps.setString(2, passwordHash);
            ps.executeUpdate();
        }
    }

    private void seedDynamoDefaultUsers() {
        seedSingleDynamoUser("admin@example.com", hashPassword("admin123"));
        seedSingleDynamoUser("user@example.com", hashPassword("user123"));
    }

    private void seedSingleDynamoUser(String username, String passwordHash) {
        Map<String, AttributeValue> item = new HashMap<>();
        item.put("id", AttributeValue.fromS("CRED#" + username));
        item.put("record_type", AttributeValue.fromS("CREDENTIAL"));
        item.put("username", AttributeValue.fromS(username));
        item.put("password_hash", AttributeValue.fromS(passwordHash));
        item.put("active", AttributeValue.fromN("1"));
        item.put("created_at", AttributeValue.fromS(utcNow()));

        try {
            dynamoClient.putItem(PutItemRequest.builder()
                .tableName(dynamoTable)
                .item(item)
                .conditionExpression("attribute_not_exists(id)")
                .build());
        } catch (ConditionalCheckFailedException ignored) {
            // Ya existe la credencial precargada
        }
    }

    public int countCredentials() throws SQLException {
        if ("dynamodb".equals(dbBackend)) {
            ScanResponse resp = dynamoClient.scan(ScanRequest.builder()
                .tableName(dynamoTable)
                .filterExpression("record_type = :rt")
                .expressionAttributeValues(Map.of(":rt", AttributeValue.fromS("CREDENTIAL")))
                .select(Select.COUNT)
                .build());
            return resp.count();
        }

        try (Connection conn = getSqliteConnection();
             Statement st = conn.createStatement();
             ResultSet rs = st.executeQuery("SELECT COUNT(*) FROM auth_credentials")) {
            return rs.next() ? rs.getInt(1) : 0;
        }
    }

    public int countSessions() throws SQLException {
        if ("dynamodb".equals(dbBackend)) {
            ScanResponse resp = dynamoClient.scan(ScanRequest.builder()
                .tableName(dynamoTable)
                .filterExpression("record_type = :rt")
                .expressionAttributeValues(Map.of(":rt", AttributeValue.fromS("SESSION")))
                .select(Select.COUNT)
                .build());
            return resp.count();
        }

        try (Connection conn = getSqliteConnection();
             Statement st = conn.createStatement();
             ResultSet rs = st.executeQuery("SELECT COUNT(*) FROM auth_sessions")) {
            return rs.next() ? rs.getInt(1) : 0;
        }
    }

    public boolean validateCredentials(String normalizedUser, String rawPassword) throws SQLException {
        String expectedHash = hashPassword(rawPassword);

        if ("dynamodb".equals(dbBackend)) {
            GetItemResponse resp = dynamoClient.getItem(GetItemRequest.builder()
                .tableName(dynamoTable)
                .key(Map.of("id", AttributeValue.fromS("CRED#" + normalizedUser)))
                .build());
            if (!resp.hasItem() || resp.item().isEmpty()) {
                return false;
            }
            Map<String, AttributeValue> item = resp.item();
            boolean active = item.containsKey("active") && "1".equals(item.get("active").n());
            String storedHash = item.containsKey("password_hash") ? item.get("password_hash").s() : "";
            return active && expectedHash.equals(storedHash);
        }

        try (Connection conn = getSqliteConnection();
             PreparedStatement ps = conn.prepareStatement(
                 "SELECT password_hash, active FROM auth_credentials WHERE username = ?"
             )) {
            ps.setString(1, normalizedUser);
            try (ResultSet rs = ps.executeQuery()) {
                if (!rs.next()) {
                    return false;
                }
                int active = rs.getInt("active");
                String storedHash = rs.getString("password_hash");
                return active == 1 && expectedHash.equals(storedHash);
            }
        }
    }

    public void logSession(String normalizedUser, boolean valid, String token) throws SQLException {
        if ("dynamodb".equals(dbBackend)) {
            Map<String, AttributeValue> item = new HashMap<>();
            item.put("id", AttributeValue.fromS("SESS#" + UUID.randomUUID()));
            item.put("record_type", AttributeValue.fromS("SESSION"));
            item.put("username", AttributeValue.fromS(normalizedUser));
            item.put("valid", AttributeValue.fromN(valid ? "1" : "0"));
            if (token != null) {
                item.put("token", AttributeValue.fromS(token));
            }
            item.put("created_at", AttributeValue.fromS(utcNow()));

            dynamoClient.putItem(PutItemRequest.builder()
                .tableName(dynamoTable)
                .item(item)
                .build());
            return;
        }

        try (Connection conn = getSqliteConnection();
             PreparedStatement ps = conn.prepareStatement(
                 "INSERT INTO auth_sessions (username, valid, token) VALUES (?, ?, ?)"
             )) {
            ps.setString(1, normalizedUser);
            ps.setInt(2, valid ? 1 : 0);
            if (token != null) {
                ps.setString(3, token);
            } else {
                ps.setNull(3, Types.VARCHAR);
            }
            ps.executeUpdate();
        }
    }

    public boolean registerCredential(String normalizedUser, String rawPassword) throws SQLException {
        String hashed = hashPassword(rawPassword);

        if ("dynamodb".equals(dbBackend)) {
            Map<String, AttributeValue> item = new HashMap<>();
            item.put("id", AttributeValue.fromS("CRED#" + normalizedUser));
            item.put("record_type", AttributeValue.fromS("CREDENTIAL"));
            item.put("username", AttributeValue.fromS(normalizedUser));
            item.put("password_hash", AttributeValue.fromS(hashed));
            item.put("active", AttributeValue.fromN("1"));
            item.put("created_at", AttributeValue.fromS(utcNow()));

            try {
                dynamoClient.putItem(PutItemRequest.builder()
                    .tableName(dynamoTable)
                    .item(item)
                    .conditionExpression("attribute_not_exists(id)")
                    .build());
                return true;
            } catch (ConditionalCheckFailedException ex) {
                return false;
            }
        }

        try (Connection conn = getSqliteConnection()) {
            insertSqliteCredential(conn, normalizedUser, hashed);
            return true;
        } catch (SQLException ex) {
            return false;
        }
    }

    public List<Map<String, Object>> listSessions() throws SQLException {
        if ("dynamodb".equals(dbBackend)) {
            ScanResponse resp = dynamoClient.scan(ScanRequest.builder()
                .tableName(dynamoTable)
                .filterExpression("record_type = :rt")
                .expressionAttributeValues(Map.of(":rt", AttributeValue.fromS("SESSION")))
                .build());

            List<Map<String, Object>> sessions = new ArrayList<>();
            for (Map<String, AttributeValue> item : resp.items()) {
                Map<String, Object> row = new LinkedHashMap<>();
                row.put("id", item.get("id").s());
                row.put("username", item.containsKey("username") ? item.get("username").s() : "");
                row.put("valid", item.containsKey("valid") ? Integer.parseInt(item.get("valid").n()) : 0);
                row.put("token", item.containsKey("token") ? item.get("token").s() : null);
                row.put("created_at", item.containsKey("created_at") ? item.get("created_at").s() : "");
                sessions.add(row);
            }
            sessions.sort((a, b) -> String.valueOf(b.get("created_at")).compareTo(String.valueOf(a.get("created_at"))));
            return sessions;
        }

        List<Map<String, Object>> rows = new ArrayList<>();
        try (Connection conn = getSqliteConnection();
             Statement st = conn.createStatement();
             ResultSet rs = st.executeQuery(
                 "SELECT id, username, valid, token, created_at FROM auth_sessions ORDER BY id DESC"
             )) {
            while (rs.next()) {
                Map<String, Object> row = new LinkedHashMap<>();
                row.put("id", rs.getInt("id"));
                row.put("username", rs.getString("username"));
                row.put("valid", rs.getInt("valid"));
                row.put("token", rs.getString("token"));
                row.put("created_at", rs.getString("created_at"));
                rows.add(row);
            }
        }
        return rows;
    }
}
