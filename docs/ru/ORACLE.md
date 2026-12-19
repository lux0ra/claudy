# Подключение Oracle Object Storage

[English](../ORACLE.md) · **Русский**

По умолчанию Claudy работает в режиме `local` и не требует аккаунта Oracle Cloud. Для режимов `object` и `hybrid` поддерживаются два способа авторизации OCI.

## Вариант А: Instance Principal (виртуальная машина Oracle Cloud)

Рекомендуется, если Claudy работает на инстансе Oracle Cloud (например, Always Free E2.1.Micro или A1.Flex):

1. Создайте **Dynamic Group** в OCI IAM, включающую ваш инстанс или compartment.
2. Добавьте IAM Policy для работы с объектами и обнаружения бакетов:
   ```text
   Allow dynamic-group <your-group> to manage objects in compartment <your-compartment>
   Allow dynamic-group <your-group> to read buckets in compartment <your-compartment>
   Allow dynamic-group <your-group> to read compartments in tenancy
   ```
3. В `.env` или в Setup Wizard выберите `OCI_AUTH_MODE=instance_principal`.

## Вариант Б: OCI Config / API-ключ (внешний VPS)

Подходит для любого Linux-сервера вне Oracle Cloud:

1. Создайте API-ключ в профиле пользователя OCI и сохраните приватный ключ и конфиг в домашнем каталоге пользователя systemd-сервиса `claudy` (`/var/lib/claudy/.oci/config` и `/var/lib/claudy/.oci/oci_api_key.pem`, владелец `claudy:claudy`, права `chmod 600`).
2. Укажите параметры в `.env` или Setup Wizard:
   ```env
   STORAGE_MODE=hybrid
   OCI_AUTH_MODE=config
   OCI_CONFIG_FILE=/var/lib/claudy/.oci/config
   OCI_CONFIG_PROFILE=DEFAULT
   OCI_REGION=eu-frankfurt-1
   OCI_SCREENSHOTS_BUCKET=screenshots
   OCI_VIDEOS_BUCKET=videos
   ```

## Обнаружение бакетов и права доступа

- Если IAM разрешает `read compartments` и `read buckets`, Claudy автоматически покажет доступные compartments и бакеты в мастере настройки.
- Если права ограничены конкретными бакетами, введите их имена вручную и нажмите **Test Read/Write** для проверки чтения и записи.

> [!IMPORTANT]
> Claudy никогда не создаёт, не изменяет и не удаляет бакеты, IAM-политики и правила Lifecycle. Если в бакете OCI активно правило автоудаления Lifecycle, в админ-панели отобразится предупреждение, так как оно может удалить закреплённые файлы.
