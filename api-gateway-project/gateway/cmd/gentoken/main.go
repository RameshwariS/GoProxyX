package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// minSecretLen must match the check in the gateway's main.go, otherwise the
// tool happily signs tokens the gateway will always reject.
const minSecretLen = 32

func main() {
	userID := flag.String("user", "", "user id to place in the token (item-service expects a numeric id, e.g. 1)")
	secret := flag.String("secret", os.Getenv("JWT_SECRET"), "JWT signing secret (defaults to $JWT_SECRET)")
	expiresIn := flag.Duration("expires", 24*time.Hour, "token lifetime")
	flag.Parse()

	if *userID == "" {
		log.Fatal("missing required --user value")
	}
	if *secret == "" {
		log.Fatal("no secret: set JWT_SECRET or pass --secret (must match the gateway's JWT_SECRET)")
	}
	if len(*secret) < minSecretLen {
		log.Fatalf("secret is %d characters; the gateway requires at least %d", len(*secret), minSecretLen)
	}

	claims := jwt.MapClaims{
		"user_id": *userID,
		"exp":     time.Now().Add(*expiresIn).Unix(),
		"iat":     time.Now().Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signedToken, err := token.SignedString([]byte(*secret))
	if err != nil {
		log.Fatalf("sign token: %v", err)
	}

	fmt.Println(signedToken)
}
