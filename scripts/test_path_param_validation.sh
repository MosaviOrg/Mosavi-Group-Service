#!/bin/bash

# Path parameter validation test script
# Used to test the ValidatePathParams middleware

BASE_URL="http://localhost:9004"
PUBKEY="test_pubkey_1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"
USER_AGENT="Version/1.8.2 OS/ios"

echo "============================================"
echo "Path parameter validation test"
echo "============================================"
echo ""

# Test 1: path parameter missing (group_id is empty)
echo "📋 Test 1: path parameter missing (group_id is empty)"
echo "Request: POST /v1/groups//admin/add"
echo "Expected: code=6406, msg contains 'group_id: group_id is required'"
echo "--------------------------------------------"
curl -X POST "${BASE_URL}/v1/groups//admin/add" \
  -H "User-Agent: ${USER_AGENT}" \
  -H "pubkey: ${PUBKEY}" \
  -H "Content-Type: application/json" \
  -d '{"admin_list": ["pubkey1", "pubkey2"]}' \
  -w "\nHTTP Status: %{http_code}\n" \
  -s | jq '.'
echo ""
echo ""

# Test 2: normal request (group_id exists)
echo "📋 Test 2: normal request (group_id exists)"
echo "Request: POST /v1/groups/test_group_123/admin/add"
echo "Expected: handled normally (may return another error because of business logic, but not 6406)"
echo "--------------------------------------------"
curl -X POST "${BASE_URL}/v1/groups/test_group_123/admin/add" \
  -H "User-Agent: ${USER_AGENT}" \
  -H "pubkey: ${PUBKEY}" \
  -H "Content-Type: application/json" \
  -d '{"admin_list": ["pubkey1", "pubkey2"]}' \
  -w "\nHTTP Status: %{http_code}\n" \
  -s | jq '.'
echo ""
echo ""

# Test 3: RemoveAdmin path parameter missing
echo "📋 Test 3: RemoveAdmin path parameter missing"
echo "Request: POST /v1/groups//admin/remove"
echo "Expected: code=6406, msg contains 'group_id: group_id is required'"
echo "--------------------------------------------"
curl -X POST "${BASE_URL}/v1/groups//admin/remove" \
  -H "User-Agent: ${USER_AGENT}" \
  -H "pubkey: ${PUBKEY}" \
  -H "Content-Type: application/json" \
  -d '{"admin_list": ["pubkey1"]}' \
  -w "\nHTTP Status: %{http_code}\n" \
  -s | jq '.'
echo ""
echo ""

# Test 4: an endpoint that needs no path parameter (CreateGroup)
echo "📋 Test 4: an endpoint that needs no path parameter (CreateGroup)"
echo "Request: POST /v1/groups/create"
echo "Expected: no error because of path parameters (may fail because of other parameter validation)"
echo "--------------------------------------------"
curl -X POST "${BASE_URL}/v1/groups/create" \
  -H "User-Agent: ${USER_AGENT}" \
  -H "pubkey: ${PUBKEY}" \
  -H "Content-Type: application/json" \
  -d '{"name": "test_group"}' \
  -w "\nHTTP Status: %{http_code}\n" \
  -s | jq '.'
echo ""
echo ""

echo "============================================"
echo "Test finished"
echo "============================================"

