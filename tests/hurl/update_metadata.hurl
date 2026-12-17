# ============================================
# Happy Path: update the group name
# Note: metadataVer must match the actual value in the database and increases by 1 after each successful call
# ============================================
POST {{base_url}}/v1/groups/{{group_id}}/metadata/update
Content-Type: application/json
pubkey: {{actor_pubkey}}
User-Agent: Version/1.8.2 Build/264 OS/ios
TimeStamp: {{timestamp}}
{
    "versionNumber": {
        "memberVer": 1,
        "genkeyVer": 1,
        "metadataVer": 5
    },
    "name": "encrypted-new-group-name",
    "metadataEncryptPubkey": "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
    "eventList": []
}

HTTP 200
[Asserts]
jsonpath "$.code" == 0
jsonpath "$.data.groupId" == "0e50b6670c79f6f085a4bbf8bb48b7b95cea45231f516bd0473e8083bc15e968"

# Capture the new version number for later Happy Path use
[Captures]
current_metadata_ver: jsonpath "$.data.versionNumber.metadataVer"


# ============================================
# Error Case: missing pubkey header
# ============================================
POST {{base_url}}/v1/groups/{{group_id}}/metadata/update
Content-Type: application/json
User-Agent: Version/1.8.2 Build/264 OS/ios
TimeStamp: {{timestamp}}
{
    "versionNumber": {
        "memberVer": 1,
        "genkeyVer": 1,
        "metadataVer": 1
    },
    "metadataEncryptPubkey": "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
    "eventList": []
}

HTTP 200
[Asserts]
jsonpath "$.code" == 6404


# ============================================
# Error Case: group does not exist
# ============================================
POST {{base_url}}/v1/groups/non-existent-group-id/metadata/update
Content-Type: application/json
pubkey: {{actor_pubkey}}
User-Agent: Version/1.8.2 Build/264 OS/ios
TimeStamp: {{timestamp}}
{
    "versionNumber": {
        "memberVer": 1,
        "genkeyVer": 1,
        "metadataVer": 1
    },
    "metadataEncryptPubkey": "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
    "eventList": []
}

HTTP 200
[Asserts]
jsonpath "$.code" == 6601


# ============================================
# Error Case: version number mismatch
# ============================================
POST {{base_url}}/v1/groups/{{group_id}}/metadata/update
Content-Type: application/json
pubkey: {{actor_pubkey}}
User-Agent: Version/1.8.2 Build/264 OS/ios
TimeStamp: {{timestamp}}
{
    "versionNumber": {
        "memberVer": 999,
        "genkeyVer": 999,
        "metadataVer": 999
    },
    "metadataEncryptPubkey": "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
    "eventList": []
}

HTTP 200
[Asserts]
jsonpath "$.code" == 6407
