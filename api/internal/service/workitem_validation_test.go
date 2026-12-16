package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestValidateWorkItemTitle_TooLong(t *testing.T) {
	err := validateWorkItemTitle(strings.Repeat("x", model.MaxWorkItemTitleLen+1))
	if err == nil {
		t.Fatal("expected error for oversize title")
	}
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("expected ErrValidation, got %v", err)
	}
}

func TestValidateWorkItemTitle_WithinLimit(t *testing.T) {
	if err := validateWorkItemTitle(strings.Repeat("x", model.MaxWorkItemTitleLen)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateWorkItemDescription_Nil(t *testing.T) {
	if err := validateWorkItemDescription(nil); err != nil {
		t.Fatalf("expected no error for nil description, got %v", err)
	}
}

func TestValidateWorkItemDescription_TooLong(t *testing.T) {
	big := strings.Repeat("x", model.MaxWorkItemDescriptionLen+1)
	if err := validateWorkItemDescription(&big); err == nil {
		t.Fatal("expected error for oversize description")
	}
}

// The limit counts characters, as its message says, not bytes.
func TestValidateWorkItemDescription_CountsCharacters(t *testing.T) {
	atLimit := strings.Repeat("漢", model.MaxWorkItemDescriptionLen)
	if err := validateWorkItemDescription(&atLimit); err != nil {
		t.Fatalf("exactly the limit in 3-byte characters: %v", err)
	}
	over := atLimit + "漢"
	if err := validateWorkItemDescription(&over); !errors.Is(err, model.ErrValidation) {
		t.Fatalf("one character over: %v, want ErrValidation", err)
	}
}

func TestValidateWorkItemCustomFields_TooMany(t *testing.T) {
	cf := make(map[string]interface{}, model.MaxWorkItemCustomFields+1)
	for i := 0; i <= model.MaxWorkItemCustomFields; i++ {
		cf[string(rune('a'+i%26))+strings.Repeat("0", i/26+1)] = "v"
	}
	if len(cf) <= model.MaxWorkItemCustomFields {
		t.Skipf("map builder underflowed: got %d keys", len(cf))
	}
	if err := validateWorkItemCustomFields(cf); err == nil {
		t.Fatal("expected error for too many custom fields")
	}
}

func TestValidateWorkItemCustomFields_KeyTooLong(t *testing.T) {
	cf := map[string]interface{}{strings.Repeat("k", model.MaxWorkItemCustomFieldKey+1): "v"}
	if err := validateWorkItemCustomFields(cf); err == nil {
		t.Fatal("expected error for oversize custom field key")
	}
}
