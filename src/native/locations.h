#pragma once
#include "platform.h"

namespace foldarc {
// Keys are navigation identities. The host supplies the same display names to
// the session for location search. Never reconstruct paths from these labels.
inline const QJsonObject &locationNames() {
    static const QJsonObject names{{QDir::rootPath(), platform::rootVolumeName()}};
    return names;
}

inline QString locationName(const QString &path, const QString &fallback) {
    return locationNames().value(path).toString(fallback);
}

inline QString directoryKind(const QString &path) {
    return path == QDir::rootPath() ? "drive" : "folder";
}

class DirectoryModel final : public QFileSystemModel {
  public:
    using QFileSystemModel::QFileSystemModel;
    QVariant data(const QModelIndex &index, int role = Qt::DisplayRole) const override {
        const auto value = QFileSystemModel::data(index, role);
        if (role == Qt::DisplayRole && index.column() == 0 && !index.parent().isValid())
            return locationName(filePath(index), value.toString());
        return value;
    }
};
} // namespace foldarc
