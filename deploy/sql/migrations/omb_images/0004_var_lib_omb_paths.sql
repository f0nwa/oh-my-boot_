-- Consolidate /var/lib/omb-images/iso -> /var/lib/omb/images/iso in local storage records.

UPDATE storages
SET root = '/var/lib/omb/images/iso'
WHERE root = '/var/lib/omb-images/iso'
  AND NOT EXISTS (SELECT 1 FROM storages s2 WHERE s2.root = '/var/lib/omb/images/iso');

UPDATE storages
SET root = '/var/lib/omb/images' || substring(root FROM length('/var/lib/omb-images') + 1)
WHERE root LIKE '/var/lib/omb-images/%'
  AND NOT EXISTS (
      SELECT 1 FROM storages s2
      WHERE s2.root = '/var/lib/omb/images' || substring(storages.root FROM length('/var/lib/omb-images') + 1)
  );
