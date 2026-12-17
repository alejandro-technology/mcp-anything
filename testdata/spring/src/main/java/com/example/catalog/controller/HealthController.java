package com.example.catalog.controller;

import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RestController;

@RestController
public class HealthController {

    /** Health check endpoint. */
    @GetMapping("/health")
    public Object health() {
        return java.util.Map.of("ok", true);
    }
}
