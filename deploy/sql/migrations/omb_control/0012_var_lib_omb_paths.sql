-- Consolidate /var/lib/omb-images/* -> /var/lib/omb/images/* in stored storage_root metadata.

UPDATE windows_profiles
SET storage_root = '/var/lib/omb/images' || substring(storage_root FROM length('/var/lib/omb-images') + 1)
WHERE storage_root = '/var/lib/omb-images' OR storage_root LIKE '/var/lib/omb-images/%';

UPDATE image_inspections
SET storage_root = '/var/lib/omb/images' || substring(storage_root FROM length('/var/lib/omb-images') + 1)
WHERE storage_root = '/var/lib/omb-images' OR storage_root LIKE '/var/lib/omb-images/%';

UPDATE windows_boot_images
SET storage_root = '/var/lib/omb/images' || substring(storage_root FROM length('/var/lib/omb-images') + 1)
WHERE storage_root = '/var/lib/omb-images' OR storage_root LIKE '/var/lib/omb-images/%';

UPDATE windows_install_images
SET storage_root = '/var/lib/omb/images' || substring(storage_root FROM length('/var/lib/omb-images') + 1)
WHERE storage_root = '/var/lib/omb-images' OR storage_root LIKE '/var/lib/omb-images/%';
