-- View of the groups a user has left
-- Used to quickly query the groups the user has left and not rejoined
-- Logic: find the last leave record that has no rejoin after it

CREATE VIEW v_user_left_groups AS
WITH last_left AS (
    SELECT
        group_id,
        member_pubkey,
        MAX(left_ver) AS max_left_ver
    FROM group_members
    WHERE left_ver IS NOT NULL
    GROUP BY group_id, member_pubkey
)
SELECT
    gm.group_id,
    gm.member_pubkey,
    ll.max_left_ver AS left_ver,
    gm.left_at,
    gm.left_info
FROM last_left ll
JOIN group_members gm
  ON gm.group_id = ll.group_id
 AND gm.member_pubkey = ll.member_pubkey
 AND gm.left_ver = ll.max_left_ver
WHERE NOT EXISTS (
    SELECT 1
    FROM group_members g2
    WHERE g2.group_id = ll.group_id
      AND g2.member_pubkey = ll.member_pubkey
      AND g2.join_ver > ll.max_left_ver
);

-- Usage example:
-- Query the groups the user has left
-- SELECT * FROM v_user_left_groups
-- WHERE member_pubkey = 'xxx';



