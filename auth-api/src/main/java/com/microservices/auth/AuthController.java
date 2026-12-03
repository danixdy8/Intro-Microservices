package com.microservices.auth;

import org.springframework.http.HttpStatus;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.*;

import java.sql.SQLException;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.UUID;

@RestController
public class AuthController {

    private final DatabaseInitializer db;

    public AuthController(DatabaseInitializer db) {
        this.db = db;
    }

    public record AuthRequest(String username, String password) {}

    @GetMapping({"/auth/status", "/health"})
    public Map<String, Object> status() throws SQLException {
        Map<String, Object> resp = new LinkedHashMap<>();
        resp.put("service", "auth-api");
        resp.put("language", "Java / Spring Boot");
        resp.put("status", "UP");
        resp.put("backend", db.getDbBackend());
        resp.put("database", db.getTargetDatabaseName());
        resp.put("region", db.getAwsRegion());
        resp.put("credentials_count", db.countCredentials());
        resp.put("sessions_logged", db.countSessions());
        return resp;
    }

    @PostMapping("/auth/login")
    public ResponseEntity<Map<String, Object>> login(@RequestBody AuthRequest req) throws SQLException {
        if (req.username() == null || req.username().isBlank() || req.password() == null || req.password().isBlank()) {
            return ResponseEntity.badRequest().body(Map.of(
                "valid", false,
                "message", "Debe proporcionar username y password"
            ));
        }

        String normalizedUser = req.username().trim().toLowerCase();
        boolean valid = db.validateCredentials(normalizedUser, req.password());

        if (valid) {
            String token = "sess_" + UUID.randomUUID().toString().replace("-", "");
            db.logSession(normalizedUser, true, token);
            return ResponseEntity.ok(Map.of(
                "valid", true,
                "message", "Credenciales válidas",
                "username", normalizedUser,
                "token", token
            ));
        }

        db.logSession(normalizedUser, false, null);
        return ResponseEntity.status(HttpStatus.UNAUTHORIZED).body(Map.of(
            "valid", false,
            "message", "Credenciales inválidas",
            "username", normalizedUser
        ));
    }

    @PostMapping("/auth/register")
    public ResponseEntity<Map<String, Object>> register(@RequestBody AuthRequest req) throws SQLException {
        if (req.username() == null || req.username().isBlank() || req.password() == null || req.password().length() < 4) {
            return ResponseEntity.badRequest().body(Map.of(
                "message", "Username y password (mín. 4 caracteres) requeridos"
            ));
        }

        String normalizedUser = req.username().trim().toLowerCase();
        boolean created = db.registerCredential(normalizedUser, req.password());
        if (created) {
            return ResponseEntity.status(HttpStatus.CREATED).body(Map.of(
                "message", "Credencial registrada en " + db.getTargetDatabaseName(),
                "username", normalizedUser
            ));
        }
        return ResponseEntity.status(HttpStatus.CONFLICT).body(Map.of(
            "message", "La credencial ya existe en " + db.getTargetDatabaseName()
        ));
    }

    @GetMapping("/auth/sessions")
    public Map<String, Object> sessions() throws SQLException {
        List<Map<String, Object>> rows = db.listSessions();
        return Map.of("total", rows.size(), "data", rows);
    }
}
