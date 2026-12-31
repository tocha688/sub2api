<template>
  <AppLayout>
    <div class="space-y-4">
      <!-- 页头 -->
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 class="text-xl font-semibold text-gray-900 dark:text-white">
            {{ t('admin.platforms.title') }}
          </h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">
            {{ t('admin.platforms.description') }}
          </p>
        </div>
        <div class="flex items-center gap-2">
          <button class="btn btn-secondary" :disabled="loading" @click="load">
            <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
          </button>
          <button class="btn btn-primary" @click="openCreate">
            <Icon name="plus" size="md" class="mr-1" />
            {{ t('admin.platforms.create') }}
          </button>
        </div>
      </div>

      <!-- 数据流示意：平台 → 分组 → 渠道 -->
      <div class="rounded-lg border border-blue-200 bg-blue-50 p-3 text-xs text-blue-800 dark:border-blue-800 dark:bg-blue-900/20 dark:text-blue-200">
        <p class="font-medium">{{ t('admin.platforms.flow.title') }}</p>
        <p class="mt-1 leading-relaxed">{{ t('admin.platforms.flow.body') }}</p>
      </div>

      <!-- 平台列表 -->
      <div class="card overflow-hidden">
        <div class="overflow-x-auto">
          <table class="min-w-full divide-y divide-gray-200 dark:divide-dark-700">
            <thead class="bg-gray-50 dark:bg-dark-800">
              <tr>
                <th class="px-4 py-3 text-left text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-dark-400">
                  {{ t('admin.platforms.fields.id') }}
                </th>
                <th class="px-4 py-3 text-left text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-dark-400">
                  {{ t('admin.platforms.fields.displayName') }}
                </th>
                <th class="px-4 py-3 text-left text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-dark-400">
                  {{ t('admin.platforms.fields.baseUrl') }}
                </th>
                <th class="px-4 py-3 text-left text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-dark-400">
                  {{ t('admin.platforms.fields.models') }}
                </th>
                <th class="px-4 py-3 text-left text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-dark-400">
                  {{ t('admin.platforms.fields.pricing') }}
                </th>
                <th class="px-4 py-3 text-left text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-dark-400">
                  {{ t('admin.platforms.fields.accounts') }}
                </th>
                <th class="px-4 py-3 text-right text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-dark-400">
                  {{ t('admin.platforms.fields.actions') }}
                </th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-200 dark:divide-dark-700">
              <tr v-if="!loading && platforms.length === 0">
                <td colspan="7" class="px-4 py-8 text-center text-sm text-gray-500 dark:text-dark-400">
                  {{ t('admin.platforms.empty') }}
                </td>
              </tr>
              <tr
                v-for="platform in platforms"
                :key="platform.id"
                class="hover:bg-gray-50 dark:hover:bg-dark-800/50"
              >
                <td class="whitespace-nowrap px-4 py-3 text-sm">
                  <div class="flex items-center gap-2">
                    <PlatformIcon :platform="platform.id" size="sm" />
                    <span class="font-mono text-gray-900 dark:text-white">{{ platform.id }}</span>
                    <span
                      v-if="platform.builtin"
                      class="rounded-full bg-gray-100 px-2 py-0.5 text-xs text-gray-600 dark:bg-dark-700 dark:text-dark-300"
                    >
                      {{ t('admin.platforms.builtin') }}
                    </span>
                  </div>
                </td>
                <td class="whitespace-nowrap px-4 py-3 text-sm text-gray-900 dark:text-white">
                  {{ platform.display_name }}
                </td>
                <td class="max-w-xs truncate px-4 py-3 text-sm font-mono text-gray-600 dark:text-dark-300">
                  {{ platform.base_url || '—' }}
                </td>
                <td class="px-4 py-3 text-sm text-gray-600 dark:text-dark-300">
                  <span v-if="platform.models?.length">
                    {{ t('admin.platforms.modelCount', { count: platform.models.length }) }}
                  </span>
                  <span v-else-if="platform.model_mapping && Object.keys(platform.model_mapping).length">
                    {{ t('admin.platforms.modelCount', { count: Object.keys(platform.model_mapping).length }) }}
                  </span>
                  <span v-else class="text-gray-400 dark:text-dark-500">
                    {{ t('admin.platforms.allModels') }}
                  </span>
                </td>
                <td class="whitespace-nowrap px-4 py-3 text-sm">
                  <span
                    v-if="(platform.model_pricing?.length ?? 0) > 0"
                    class="rounded-full bg-emerald-100 px-2 py-0.5 text-xs font-medium text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300"
                  >
                    {{ t('admin.platforms.pricingCount', { count: platform.model_pricing!.length }) }}
                  </span>
                  <span v-else class="text-xs text-gray-400 dark:text-dark-500">
                    {{ t('admin.platforms.pricingInherited') }}
                  </span>
                </td>
                <td class="whitespace-nowrap px-4 py-3 text-sm text-gray-600 dark:text-dark-300">
                  {{ platform.builtin ? '—' : (platform.account_count ?? 0) }}
                </td>
                <td class="whitespace-nowrap px-4 py-3 text-right text-sm">
                  <template v-if="platform.builtin">
                    <span class="text-xs text-gray-400 dark:text-dark-500">
                      {{ t('admin.platforms.readonly') }}
                    </span>
                  </template>
                  <template v-else>
                    <div class="flex items-center justify-end gap-3">
                    <button class="text-primary-600 hover:underline dark:text-primary-400" @click="openEdit(platform)">
                      {{ t('common.edit') }}
                    </button>
                    <button
                      class="font-medium text-emerald-600 hover:underline dark:text-emerald-400"
                      data-testid="platform-add-keys"
                      @click="openAddKeys(platform)"
                    >
                      {{ t('admin.platforms.addKeys.action') }}
                    </button>
                    <button
                      class="mr-2 text-emerald-600 hover:underline dark:text-emerald-400"
                      data-testid="platform-test-all-models"
                      :disabled="testingPlatformId === platform.id"
                      :title="t('admin.platforms.test.allHint')"
                      @click="handleTestAllModels(platform)"
                    >
                      {{ testingPlatformId === platform.id
                        ? t('admin.platforms.test.running')
                        : t('admin.platforms.test.allAction') }}
                    </button>
                    <button
                      class="mr-2 text-gray-500 hover:underline dark:text-dark-400"
                      :disabled="testingPlatformId === platform.id"
                      :title="t('admin.platforms.test.savedHint')"
                      @click="handleTestModels(platform)"
                    >
                      {{ t('admin.platforms.test.action') }}
                    </button>
                    <button class="ml-2 border-l border-gray-200 pl-3 text-red-600 hover:underline dark:border-dark-600 dark:text-red-400" @click="handleDelete(platform)">
                      {{ t('common.delete') }}
                    </button>
                    </div>
                  </template>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <!-- 新建 / 编辑弹窗 -->
    <BaseDialog
      :show="dialogVisible"
      :title="editing ? t('admin.platforms.editTitle') : t('admin.platforms.createTitle')"
      width="extra-wide"
      @close="closeDialog"
    >
      <form id="platform-form" class="space-y-4" @submit.prevent="handleSubmit">
        <div class="grid grid-cols-1 gap-x-4 gap-y-3 md:grid-cols-2">
          <div>
            <label class="input-label">{{ t('admin.platforms.fields.displayName') }}</label>
            <input v-model="form.display_name" type="text" class="input" required />
          </div>
          <div>
            <label class="input-label">{{ t('admin.platforms.fields.id') }}</label>
            <input
              v-model="form.id"
              type="text"
              class="input font-mono"
              :disabled="editing"
              :placeholder="t('admin.platforms.idPlaceholder')"
              required
            />
            <p class="input-hint">{{ t('admin.platforms.idHint') }}</p>
          </div>
          <div class="md:col-span-2">
            <label class="input-label">{{ t('admin.platforms.fields.baseUrl') }}</label>
            <input
              v-model="form.base_url"
              type="text"
              class="input font-mono"
              placeholder="https://api.example.com/v1"
              required
            />
            <p class="input-hint">{{ t('admin.platforms.baseUrlHint') }}</p>
          </div>
        </div>

        <div>
          <div class="flex items-center justify-between gap-3">
            <label class="input-label">{{ t('admin.platforms.fields.models') }}</label>
            <button
              type="button"
              class="btn btn-secondary shrink-0"
              :disabled="fetchingModels || !form.base_url"
              :title="!form.base_url ? t('admin.platforms.models.fetchNeedBaseUrl') : ''"
              @click="handleFetchModels"
            >
              {{ fetchingModels ? t('admin.platforms.models.fetching') : t('admin.platforms.models.fetch') }}
            </button>
          </div>
          <!-- 模型清单：可视化标签列表 + 搜索 + 批量删除，比多行文本框好操作 -->
          <div class="mt-2 rounded-lg border border-gray-200 dark:border-dark-600">
            <div class="flex flex-wrap items-center gap-2 border-b border-gray-200 px-2 py-1.5 dark:border-dark-600">
              <input
                v-model="modelSearch"
                type="text"
                class="input h-8 flex-1 border-0 bg-transparent px-1 py-0 text-sm focus:ring-0 dark:bg-transparent"
                :placeholder="t('admin.platforms.modelList.searchPlaceholder')"
              />
              <span class="whitespace-nowrap text-xs text-gray-400 dark:text-dark-500">
                {{ t('admin.platforms.modelList.count', { shown: filteredModelList.length, total: modelList.length }) }}
              </span>
              <button
                type="button"
                class="text-xs text-primary-600 hover:underline dark:text-primary-400"
                :disabled="filteredModelList.length === 0"
                @click="selectAllFilteredModels"
              >
                {{ t('admin.platforms.modelList.selectAll') }}
              </button>
              <button
                type="button"
                class="text-xs text-red-600 hover:underline disabled:opacity-40 dark:text-red-400"
                :disabled="selectedModels.length === 0"
                @click="removeSelectedModels"
              >
                {{ t('admin.platforms.modelList.removeSelected', { count: selectedModels.length }) }}
              </button>
            </div>
            <div class="max-h-56 overflow-y-auto p-2">
              <div v-if="filteredModelList.length === 0" class="px-1 py-2 text-xs text-gray-400 dark:text-dark-500">
                {{ modelList.length === 0 ? t('admin.platforms.modelList.emptyList') : t('admin.platforms.modelList.noMatch') }}
              </div>
              <label
                v-for="model in filteredModelList"
                :key="model"
                class="flex cursor-pointer items-center gap-2 rounded px-1 py-0.5 text-xs hover:bg-gray-50 dark:hover:bg-dark-700"
              >
                <input
                  v-model="selectedModels"
                  type="checkbox"
                  :value="model"
                  class="accent-primary-600"
                />
                <span class="font-mono text-gray-700 dark:text-dark-200">{{ model }}</span>
                <span class="text-gray-400 dark:text-dark-500">→ {{ stripVendorPrefix(model) }}</span>
              </label>
            </div>
            <div class="flex items-center gap-2 border-t border-gray-200 px-2 py-1.5 dark:border-dark-600">
              <input
                v-model="newModelInput"
                type="text"
                class="input h-8 flex-1 font-mono text-sm"
                :placeholder="t('admin.platforms.modelList.addPlaceholder')"
                @keydown.enter.prevent="addModelFromInput"
              />
              <button type="button" class="btn btn-secondary h-8 px-2 text-xs" @click="addModelFromInput">
                {{ t('admin.platforms.modelList.add') }}
              </button>
            </div>
          </div>
          <!-- 平台尚未保存时后端拿不到账号 key，需要临时提供一个用于拉取；不会保存。 -->
          <div class="mt-2">
            <label class="input-label">{{ t('admin.platforms.models.fetchKeyLabel') }}</label>
            <input
              v-model="fetchTempKey"
              type="password"
              class="input font-mono"
              :placeholder="t('admin.platforms.models.fetchKeyPlaceholder')"
              autocomplete="off"
              data-testid="fetch-temp-key"
            />
            <p class="input-hint">{{ t('admin.platforms.models.fetchKeyHint') }}</p>
          </div>
          <p v-if="fetchModelsError" class="mt-1 text-xs text-red-600 dark:text-red-400" role="alert">
            {{ fetchModelsError }}
          </p>
          <p v-else-if="fetchModelsNotice" class="mt-1 text-xs text-green-600 dark:text-green-400">
            {{ fetchModelsNotice }}
          </p>
        </div>

        <!-- 模型映射：表格编辑，逐行校验，可从模型清单一键生成 -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h4 class="text-sm font-medium text-gray-900 dark:text-white">
                {{ t('admin.platforms.mapping.title') }}
              </h4>
              <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">
                {{ mappingRows.length === 0 ? t('admin.platforms.mapping.optionalHint') : t('admin.platforms.mapping.hint') }}
              </p>
              <p class="mt-1 text-xs text-gray-400 dark:text-dark-500">
                {{ t('admin.platforms.mapping.example') }}
              </p>
            </div>
            <div class="flex shrink-0 gap-2">
              <button
                type="button"
                class="btn btn-primary"
                :disabled="parsedModels.length === 0"
                :title="t('admin.platforms.mapping.stripPrefixHint')"
                data-testid="mapping-auto"
                @click="fillMappingStripped"
              >
                {{ t('admin.platforms.mapping.autoShort') }}
              </button>
              <button
                type="button"
                class="btn btn-secondary"
                :disabled="parsedModels.length === 0"
                :title="t('admin.platforms.mapping.fromModelsHint')"
                @click="fillMappingFromModels"
              >
                {{ t('admin.platforms.mapping.fromModels') }}
              </button>
              <button type="button" class="btn btn-secondary" @click="addMappingRow">
                {{ t('admin.platforms.mapping.add') }}
              </button>
            </div>
          </div>

          <div v-if="mappingRows.length === 0" class="mt-2 text-xs text-gray-400 dark:text-dark-500">
            {{ t('admin.platforms.mapping.empty') }}
          </div>

          <!-- 紧凑表格：表头 + 密集行，宽弹窗下大量映射一屏可见 -->
          <div v-else class="mt-3 overflow-hidden rounded-lg border border-gray-200 dark:border-dark-600">
            <div class="grid grid-cols-[1fr_1fr_2.5rem] gap-2 border-b border-gray-200 bg-gray-50 px-3 py-1.5 text-xs font-medium text-gray-500 dark:border-dark-600 dark:bg-dark-800 dark:text-dark-400">
              <span>{{ t('admin.platforms.mapping.clientPlaceholder') }}</span>
              <span>{{ t('admin.platforms.mapping.upstreamPlaceholder') }}</span>
              <span></span>
            </div>
            <div class="max-h-64 overflow-y-auto">
              <div
                v-for="row in mappingRows"
                :key="row.id"
                class="grid grid-cols-[1fr_1fr_2.5rem] items-center gap-2 border-b border-gray-100 px-3 py-1 last:border-0 dark:border-dark-700"
              >
                <input
                  v-model="row.from"
                  type="text"
                  class="input font-mono h-8 border-0 bg-transparent px-1 py-0 text-sm focus:ring-0 dark:bg-transparent"
                  :class="rowIssue(row) ? 'text-red-600 dark:text-red-400' : ''"
                  :placeholder="t('admin.platforms.mapping.clientPlaceholder')"
                />
                <input
                  v-model="row.to"
                  type="text"
                  class="input font-mono h-8 border-0 bg-transparent px-1 py-0 text-sm focus:ring-0 dark:bg-transparent"
                  :placeholder="t('admin.platforms.mapping.upstreamPlaceholder')"
                />
                <button
                  type="button"
                  class="justify-self-center text-gray-300 hover:text-red-500 dark:text-dark-500"
                  :title="t('admin.platforms.mapping.remove')"
                  @click="removeMappingRow(row.id)"
                >
                  <Icon name="trash" size="sm" />
                </button>
              </div>
            </div>
          </div>

          <p
            v-if="mappingIssues.length > 0"
            class="mt-2 text-xs text-red-600 dark:text-red-400"
          >
            {{ t('admin.platforms.mapping.issues', { count: mappingIssues.length }) }}：{{ mappingIssues.join('；') }}
          </p>
          <p
            v-else-if="mappingRows.length > 0"
            class="mt-2 text-xs text-green-600 dark:text-green-400"
          >
            {{ t('admin.platforms.mapping.ok', { count: mappingRows.length }) }}
          </p>

          <p
            v-if="mappingCoverage.missing.length > 0"
            class="mt-2 text-xs text-amber-600 dark:text-amber-400"
          >
            {{ t('admin.platforms.mapping.notCovered', { count: mappingCoverage.missing.length }) }}：{{ mappingCoverage.missing.slice(0, 5).join('、') }}{{ mappingCoverage.missing.length > 5 ? '…' : '' }}
          </p>
        </div>

        <div class="grid grid-cols-1 gap-x-4 gap-y-2 md:grid-cols-[1fr_20rem] md:items-center">
          <p class="input-hint md:col-span-2">{{ t('admin.platforms.modelsHint') }}</p>
          <div>
            <label class="input-label">{{ t('admin.platforms.fields.defaultTestModel') }}</label>
            <input v-model="form.default_test_model" type="text" class="input font-mono" />
          </div>
        </div>

        <!-- 账户设置：平台下全部账号统一使用下列配置（账号不再单独配置） -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <h4 class="text-sm font-medium text-gray-900 dark:text-white">
            {{ t('admin.platforms.accountDefaults.title') }}
          </h4>
          <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">
            {{ t('admin.platforms.accountDefaults.hint') }}
          </p>
          <div class="mt-3 grid grid-cols-1 gap-3 md:grid-cols-3">
            <div>
              <label class="input-label">{{ t('admin.platforms.accountDefaults.concurrency') }}</label>
              <input v-model.number="form.default_concurrency" type="number" min="0" class="input" :placeholder="t('admin.platforms.accountDefaults.concurrencyPlaceholder')" />
            </div>
            <div>
              <label class="input-label">{{ t('admin.platforms.accountDefaults.priority') }}</label>
              <input v-model.number="form.default_priority" type="number" min="0" class="input" :placeholder="t('admin.platforms.accountDefaults.priorityPlaceholder')" />
            </div>
            <div>
              <label class="input-label">{{ t('admin.platforms.accountDefaults.rateMultiplier') }}</label>
              <input v-model.number="form.default_rate_multiplier" type="number" min="0" step="0.01" class="input" :placeholder="t('admin.platforms.accountDefaults.rateMultiplierPlaceholder')" />
            </div>
            <div>
              <label class="input-label">{{ t('admin.platforms.accountDefaults.loadFactor') }}</label>
              <input v-model.number="form.default_load_factor" type="number" min="0" class="input" :placeholder="t('admin.platforms.accountDefaults.loadFactorPlaceholder')" />
            </div>
            <div>
              <label class="input-label">{{ t('admin.platforms.accountDefaults.baseRpm') }}</label>
              <input v-model.number="form.default_base_rpm" type="number" min="0" class="input" :placeholder="t('admin.platforms.accountDefaults.baseRpmPlaceholder')" />
            </div>
            <div>
              <label class="input-label">{{ t('admin.platforms.accountDefaults.poolModeRetryCount') }}</label>
              <input
                v-model.number="form.default_pool_mode_retry_count"
                type="number"
                min="0"
                max="10"
                class="input"
                :placeholder="t('admin.platforms.accountDefaults.poolModeRetryCountPlaceholder')"
              />
            </div>
            <div>
              <label class="input-label">{{ t('admin.platforms.accountDefaults.minRequestInterval') }}</label>
              <input
                v-model.number="form.default_min_request_interval_seconds"
                type="number"
                min="0"
                max="3600"
                class="input"
                :placeholder="t('admin.platforms.accountDefaults.minRequestIntervalPlaceholder')"
              />
              <p class="input-hint">{{ t('admin.platforms.accountDefaults.minRequestIntervalHint') }}</p>
            </div>
            <div>
              <label class="input-label">{{ t('admin.platforms.accountDefaults.quotaResetSeconds') }}</label>
              <input
                v-model.number="form.default_quota_reset_seconds"
                type="number"
                min="-1"
                max="604800"
                class="input"
                :placeholder="t('admin.platforms.accountDefaults.quotaResetSecondsPlaceholder')"
              />
              <p class="input-hint">{{ t('admin.platforms.accountDefaults.quotaResetSecondsHint') }}</p>
            </div>
            <div>
              <label class="input-label">{{ t('admin.platforms.accountDefaults.defaultProxy') }}</label>
              <select v-model="form.default_proxy_mode" class="input" data-testid="platform-default-proxy-mode">
                <option value="none">{{ t('admin.platforms.accountDefaults.defaultProxyModeNone') }}</option>
                <option value="specified">{{ t('admin.platforms.accountDefaults.defaultProxyModeSpecified') }}</option>
                <option value="pool">{{ t('admin.platforms.accountDefaults.defaultProxyModePool') }}</option>
                <option value="rotate">{{ t('admin.platforms.accountDefaults.defaultProxyModeRotate') }}</option>
              </select>
              <div v-if="form.default_proxy_mode === 'specified'" class="mt-2">
                <ProxySelector
                  :model-value="form.default_proxy_id ?? null"
                  :proxies="proxies"
                  @update:model-value="form.default_proxy_id = $event"
                />
              </div>
              <p class="input-hint">{{ t('admin.platforms.accountDefaults.defaultProxyHint') }}</p>
            </div>
            <div class="flex items-center justify-between">
              <span class="text-sm text-gray-700 dark:text-dark-200">
                {{ t('admin.platforms.accountDefaults.probeEnabled') }}
              </span>
              <Toggle v-model="probeEnabledDefault" />
            </div>
            <div class="md:col-span-3">
              <label class="input-label">{{ t('admin.platforms.accountDefaults.notes') }}</label>
              <textarea
                v-model="form.notes"
                rows="2"
                class="input"
                :placeholder="t('admin.platforms.accountDefaults.notesPlaceholder')"
              ></textarea>
              <p class="input-hint">{{ t('admin.platforms.accountDefaults.notesHint') }}</p>
            </div>
          </div>
        </div>

        <!-- 平台级模型定价：分组/渠道未定价时生效 -->
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <div class="flex items-center justify-between gap-3">
            <div class="min-w-0">
              <h4 class="text-sm font-medium text-gray-900 dark:text-white">
                {{ t('admin.platforms.pricing.title') }}
                <span class="ml-1 font-normal text-gray-400 dark:text-dark-500">{{ t('admin.platforms.optionalTag') }}</span>
              </h4>
              <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">
                {{ t('admin.platforms.pricing.optionalHint') }}
              </p>
            </div>
            <div class="flex shrink-0 flex-wrap justify-end gap-2">
              <button
                type="button"
                class="btn btn-secondary"
                data-testid="platform-pricing-add-all"
                @click="addPricingEntry(['*'])"
              >
                {{ t('admin.platforms.pricing.addAll') }}
              </button>
              <button type="button" class="btn btn-secondary" @click="addPricingEntry()">
                {{ t('admin.platforms.pricing.add') }}
              </button>
            </div>
          </div>
          <div v-if="pricingEntries.length > 0" ref="pricingListRef" class="mt-3 space-y-3">
            <PricingEntryCard
              v-for="(entry, idx) in pricingEntries"
              :key="idx"
              :ref="(el) => setPricingCardRef(el, idx)"
              :entry="entry"
              :platform="form.id || 'custom'"
              :suggestions="pricingSuggestionsFor(entry)"
              :label-for="pricingModelLabel"
              hide-token-intervals
              simple-mode
              @update="pricingEntries[idx] = $event"
              @remove="pricingEntries.splice(idx, 1)"
            />
          </div>
        </div>

        <div class="flex items-center justify-between">
          <span class="text-sm text-gray-700 dark:text-dark-200">
            {{ t('admin.platforms.fields.enabled') }}
          </span>
          <Toggle v-model="form.enabled" />
        </div>

        <div
          v-if="formError"
          ref="formErrorRef"
          role="alert"
          class="rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/30 dark:text-red-400"
        >
          {{ formError }}
        </div>
      </form>

      <template #footer>
        <button class="btn btn-secondary" @click="closeDialog">
          {{ t('common.cancel') }}
        </button>
        <button class="btn btn-primary" :disabled="saving" @click="handleSubmit">
          {{ saving ? t('common.saving') : t('common.save') }}
        </button>
      </template>
    </BaseDialog>

    <PlatformAddKeysModal
      :show="addKeysVisible"
      :platform-id="addKeysPlatform?.id ?? ''"
      :platform-name="addKeysPlatform?.display_name ?? ''"
      :platform="addKeysPlatform"
      :start-index="(addKeysPlatform?.account_count ?? 0) + 1"
      :default-group-id="addKeysDefaultGroupId"
      @close="addKeysVisible = false"
      @added="load"
      @create-key="goCreateKey"
    />

    <!-- 批量测试结果 -->
    <BaseDialog
      :show="testDialogVisible"
      :title="t('admin.platforms.test.title')"
      width="wide"
      @close="testDialogVisible = false"
    >
      <!-- 后台任务：进度 -->
      <div v-if="testJob" class="space-y-3">
        <div class="flex items-center gap-3 text-sm text-gray-700 dark:text-dark-200">
          <span>{{ t('admin.platforms.test.progress', { done: testJob.Done, total: testJob.Total }) }}</span>
          <span class="text-xs text-gray-400 dark:text-dark-500">
            {{ t('admin.platforms.test.summary', {
              total: testJob.Total,
              passed: testJob.Passed,
              unavailable: testJob.Failed,
              timedOut: testJob.TimedOut,
              unstable: 0
            }) }}
          </span>
        </div>
        <div class="h-2 w-full overflow-hidden rounded-full bg-gray-200 dark:bg-dark-700">
          <div
            class="h-full rounded-full bg-primary-500 transition-all"
            :style="{ width: (testJob.Total ? Math.round((testJob.Done / testJob.Total) * 100) : 0) + '%' }"
          ></div>
        </div>
        <p v-if="testJob.Status === 'running'" class="text-xs text-gray-500 dark:text-dark-400">
          {{ t('admin.platforms.test.runningHint') }}
        </p>
        <p v-if="testJob.Status === 'failed'" class="text-xs text-red-600 dark:text-red-400">
          {{ testJob.Error || t('admin.platforms.test.jobFailed') }}
        </p>
        <div class="max-h-96 overflow-auto rounded-lg border border-gray-200 dark:border-dark-600">
          <table class="min-w-full divide-y divide-gray-200 text-sm dark:divide-dark-700">
            <thead class="bg-gray-50 dark:bg-dark-800">
              <tr>
                <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">{{ t('admin.platforms.test.model') }}</th>
                <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">{{ t('admin.platforms.test.status') }}</th>
                <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">{{ t('admin.platforms.test.latency') }}</th>
                <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">{{ t('admin.platforms.test.detail') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr v-for="item in jobResults" :key="item.model" :data-test-state="testState(item)">
                <td class="px-3 py-2 font-mono text-xs text-gray-900 dark:text-white">{{ item.model }}</td>
                <td class="px-3 py-2">
                  <span class="whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-medium" :class="TEST_STATE_BADGE[testState(item)]">
                    {{ t(TEST_STATE_LABEL[testState(item)]) }}
                  </span>
                </td>
                <td class="whitespace-nowrap px-3 py-2 text-xs text-gray-600 dark:text-dark-300">{{ item.latency_ms }}ms</td>
                <td class="px-3 py-2 text-xs text-gray-500 dark:text-dark-400">
                  <span class="break-all" :title="item.error || undefined">{{ testDetail(item) }}</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div v-else-if="testSummary" class="space-y-3">
        <div class="text-sm text-gray-700 dark:text-dark-200">
          {{ t('admin.platforms.test.summary', {
            total: testSummary.total,
            passed: testSummary.passed,
            unavailable: testUnavailable.length,
            timedOut: testTimedOut.length,
            unstable: testUnstable.length
          }) }}
        </div>
        <p v-if="testUnavailable.length > 0" class="text-xs text-gray-500 dark:text-dark-400">
          {{ t('admin.platforms.test.unavailableHint') }}
        </p>
        <p v-if="testUnstable.length > 0" class="text-xs text-orange-600 dark:text-orange-400">
          {{ t('admin.platforms.test.unstableHint') }}
        </p>
        <p v-if="testTimedOut.length > 0" class="text-xs text-amber-600 dark:text-amber-400">
          {{ t('admin.platforms.test.timeoutHint') }}
        </p>
        <div class="max-h-96 overflow-auto rounded-lg border border-gray-200 dark:border-dark-600">
          <table class="min-w-full divide-y divide-gray-200 text-sm dark:divide-dark-700">
            <thead class="bg-gray-50 dark:bg-dark-800">
              <tr>
                <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">{{ t('admin.platforms.test.model') }}</th>
                <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">{{ t('admin.platforms.test.status') }}</th>
                <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">{{ t('admin.platforms.test.latency') }}</th>
                <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-dark-400">{{ t('admin.platforms.test.detail') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr v-for="item in sortedTestResults" :key="item.model" :data-test-state="testState(item)">
                <td class="px-3 py-2 font-mono text-xs text-gray-900 dark:text-white">{{ item.model }}</td>
                <td class="px-3 py-2">
                  <span
                    class="whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-medium"
                    :class="TEST_STATE_BADGE[testState(item)]"
                  >
                    {{ t(TEST_STATE_LABEL[testState(item)]) }}
                  </span>
                </td>
                <td class="whitespace-nowrap px-3 py-2 text-xs text-gray-600 dark:text-dark-300">{{ item.latency_ms }}ms</td>
                <td class="px-3 py-2 text-xs text-gray-500 dark:text-dark-400">
                  <span class="break-all" :title="item.error || undefined">{{ testDetail(item) }}</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
      <template #footer>
        <button class="btn btn-secondary" @click="testDialogVisible = false">{{ t('common.close') }}</button>
        <button
          v-if="testJob && testJob.Status === 'done' && testJob.Passed > 0"
          class="btn btn-primary"
          data-testid="platform-test-use-available"
          :disabled="applyingAvailable"
          :title="t('admin.platforms.test.useAvailableHint')"
          @click="applyAvailableModels"
        >
          {{ applyingAvailable ? t('admin.platforms.test.usingAvailable') : t('admin.platforms.test.useAvailable') }}
        </button>
        <button
          v-else-if="testUnavailable.length > 0"
          class="btn btn-primary"
          data-testid="platform-test-remove-unavailable"
          :disabled="removingUnavailable"
          @click="removeUnavailableModels"
        >
          {{ removingUnavailable ? t('admin.platforms.test.removing') : t('admin.platforms.test.removeUnavailable') }}
        </button>
      </template>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import ProxySelector from '@/components/common/ProxySelector.vue'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import PricingEntryCard from '@/components/admin/channel/PricingEntryCard.vue'
import PlatformAddKeysModal from '@/views/admin/PlatformAddKeysModal.vue'
import { modelTestState, sortModelTestResults, type ModelTestState } from '@/views/admin/platformModelState'
import type { PricingFormEntry } from '@/components/admin/channel/types'
import {
  apiPricingEntryToForm,
  createDefaultTimePricingForm,
  formPricingEntryToAPI
} from '@/components/admin/channel/types'
import { adminAPI } from '@/api/admin'
import type { CustomPlatform } from '@/api/admin/platforms'
import type { ChannelModelPricing } from '@/api/admin/channels'
import type { Proxy } from '@/types'
import { setPlatformCatalog } from '@/constants/platformCatalog'
import { useAppStore } from '@/stores/app'

const { t } = useI18n()
const appStore = useAppStore()
const router = useRouter()

const platforms = ref<CustomPlatform[]>([])
const proxies = ref<Proxy[]>([])
const loading = ref(false)
const saving = ref(false)

const dialogVisible = ref(false)
const editing = ref(false)
const formError = ref('')

const form = ref<CustomPlatform>(emptyForm())
const modelsText = ref('')
interface MappingRow { id: number; from: string; to: string }
const mappingRows = ref<MappingRow[]>([])
let mappingRowSeq = 0
function nextRowID(): number {
  mappingRowSeq += 1
  return mappingRowSeq
}

/** 定价编辑条目（表单态）。价格按「每百万 token」展示，与渠道/分组编辑器一致。 */
const pricingEntries = ref<PricingFormEntry[]>([])
const pricingListRef = ref<HTMLElement | null>(null)

/** 定价时可选的模型：客户端实际能调用的名字——映射的左侧，加上没被映射改名的清单项。 */
const pricingModelSuggestions = computed<string[]>(() => {
  const mapping = parsedMapping.value
  const renamed = new Set(Object.values(mapping))
  const names = [
    '*',
    ...Object.keys(mapping),
    ...parsedModels.value.filter((m) => !(m.toLowerCase() in mapping) && !renamed.has(m)),
  ]
  return [...new Set(names)]
})

/** `*` 通配在界面上叫「全部模型」，不让用户猜星号是什么。 */
function pricingModelLabel(model: string): string {
  return model === '*' ? t('admin.platforms.pricing.allModels') : model
}

/** 每条定价的候选：藏掉其他定价条目里已经用过的模型，避免同一个模型配出两条价。 */
function pricingSuggestionsFor(entry: PricingFormEntry): string[] {
  const mine = new Set(entry.models.map((m) => m.toLowerCase()))
  const taken = new Set(
    pricingEntries.value
      .filter((other) => other !== entry)
      .flatMap((other) => other.models.map((m) => m.toLowerCase()))
  )
  return pricingModelSuggestions.value.filter((m) => {
    const key = m.toLowerCase()
    return mine.has(key) || !taken.has(key)
  })
}

function emptyPricingEntry(): PricingFormEntry {
  return {
    models: [],
    billing_mode: 'token',
    input_price: null,
    output_price: null,
    cache_write_price: null,
    cache_write_1h_price: null,
    cache_write_12h_price: null,
    cache_read_price: null,
    fast_multiplier: null,
    flex_multiplier: null,
    ultrafast_multiplier: null,
    reasoning_effort_multipliers: null,
    image_input_price: null,
    image_output_price: null,
    per_request_price: null,
    intervals: [],
    time_pricing: createDefaultTimePricingForm()
  }
}

/**
 * 新增定价条目。models 可预置（「全部模型统一价」传 ['*']）。
 * 条目加在按钮下方，矮屏上会落到弹窗可视区外——点完要滚过去，否则像是没反应。
 */
async function addPricingEntry(models: string[] = []) {
  pricingEntries.value.push({ ...emptyPricingEntry(), models })
  await nextTick()
  // 预置了模型的条目默认折叠（和已保存的条目一致）；刚点出来的这条必须展开，
  // 否则只看到一行标题、找不到填价格的地方。
  pricingCards[pricingEntries.value.length - 1]?.expand?.()
  await nextTick()
  pricingListRef.value?.lastElementChild?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
}

/** v-for 里定价条目的组件实例，按下标存（Vue 不保证 ref 数组与源数组同序）。 */
const pricingCards: Array<{ expand?: () => void } | null> = []
function setPricingCardRef(el: unknown, idx: number) {
  pricingCards[idx] = el as { expand?: () => void } | null
}

/** API 定价 ↔ 表单：换算与渠道定价共用同一套，避免平台页漏字段或单位不一致。 */
function pricingFromAPI(list: ChannelModelPricing[] | undefined): PricingFormEntry[] {
  return (list ?? []).filter((entry) => (entry.models ?? []).length > 0).map(apiPricingEntryToForm)
}

function pricingToAPI(list: PricingFormEntry[]): ChannelModelPricing[] {
  return list.map((entry) => formPricingEntryToAPI(entry, ''))
}

function emptyForm(): CustomPlatform {
  return {
    id: '',
    display_name: '',
    base_url: '',
    gateway: 'openai',
    models: [],
    model_mapping: {},
    default_test_model: '',
    enabled: true,
    // 留空 = 沿用系统默认；不留 0，否则输入框里孤零零一个「0」没人知道什么意思。
    default_concurrency: undefined,
    default_priority: undefined,
    default_rate_multiplier: undefined,
    default_load_factor: undefined,
    default_base_rpm: undefined,
    default_probe_enabled: undefined,
    default_pool_mode_retry_count: undefined,
    default_min_request_interval_seconds: undefined,
    default_quota_reset_seconds: undefined,
    default_proxy_mode: 'rotate',
    default_proxy_id: null,
    notes: ''
  }
}

/** 数字输入框清空后 v-model 给的是空串，转回 undefined，交给后端按「未设置」处理。 */
function numberOrUndefined(value: unknown): number | undefined {
  if (value === '' || value === null || value === undefined) return undefined
  const n = Number(value)
  return Number.isFinite(n) ? n : undefined
}

/**
 * 探测开关：default_probe_enabled 为三态（undefined = 不指定，沿用系统默认）。
 * Toggle 只能表达布尔，因此用一个独立开关表示「是否显式指定」，未指定时不写字段。
 */
const probeEnabledDefault = computed({
  get: () => form.value.default_probe_enabled === true,
  set: (value: boolean) => {
    form.value.default_probe_enabled = value
  }
})

/** 模型清单：可视化列表编辑；modelsText 保留为字符串镜像给旧的映射填充逻辑用。 */
const modelList = ref<string[]>([])
const modelSearch = ref('')
const selectedModels = ref<string[]>([])
const newModelInput = ref('')

const filteredModelList = computed(() => {
  const q = modelSearch.value.trim().toLowerCase()
  if (!q) return modelList.value
  return modelList.value.filter((m) => m.toLowerCase().includes(q))
})

const parsedModels = computed(() => modelList.value)

function syncModelsText() {
  modelsText.value = modelList.value.join('\n')
}

function addModelFromInput() {
  const val = newModelInput.value.trim().toLowerCase()
  if (!val) return
  if (!modelList.value.includes(val)) {
    modelList.value.push(val)
    syncModelsText()
  }
  newModelInput.value = ''
}

function selectAllFilteredModels() {
  const set = new Set(selectedModels.value)
  for (const m of filteredModelList.value) set.add(m)
  selectedModels.value = [...set]
}

function removeSelectedModels() {
  const drop = new Set(selectedModels.value)
  if (drop.size === 0) return
  modelList.value = modelList.value.filter((m) => !drop.has(m))
  selectedModels.value = []
  syncModelsText()
}

/** 逐行校验：返回该行的问题 key，无问题返回空串。 */
function rowIssue(row: MappingRow): string {
  const from = row.from.trim()
  const to = row.to.trim()
  if (!from && !to) return ''
  if (!from) return 'emptyFrom'
  if (!to) return 'emptyTo'
  if (/\s/.test(from)) return 'spaceInFrom'
  // 恒等映射（from === to）是合法用法：它把模型显式列入白名单。
  return ''
}

/** 所有非空行的问题列表（用于汇总提示）。 */
const mappingIssues = computed(() => {
  const issues: string[] = []
  const seen = new Set<string>()
  mappingRows.value.forEach((row, idx) => {
    const from = row.from.trim()
    if (!from && !row.to.trim()) return
    const issue = rowIssue(row)
    if (issue) {
      issues.push(`#${idx + 1} ${t('admin.platforms.mapping.issue.' + issue)}`)
      return
    }
    const key = from.toLowerCase()
    if (seen.has(key)) {
      issues.push(`#${idx + 1} ${t('admin.platforms.mapping.issue.duplicate', { name: from })}`)
      return
    }
    seen.add(key)
  })
  return issues
})

/** 提交用映射：仅取校验通过的行。 */
const parsedMapping = computed(() => {
  const out: Record<string, string> = {}
  for (const row of mappingRows.value) {
    const from = row.from.trim().toLowerCase()
    const to = row.to.trim().toLowerCase()
    if (!from || !to || rowIssue(row)) continue
    out[from] = to
  }
  return out
})

/**
 * 覆盖率：模型清单里有、但映射未覆盖的模型。
 * 未覆盖时账号按「模型名→自身」透传，所以清单内的模型天然可用；
 * 这里只提示哪些模型没有显式别名。
 */
const mappingCoverage = computed(() => {
  const mapped = new Set(Object.keys(parsedMapping.value))
  const missing = parsedModels.value.filter((model) => !mapped.has(model))
  return { missing }
})

/**
 * 模型名规范化：统一转小写并去掉首尾空白。
 *
 * 上游模型名大小写不统一（有些平台返回 GLM-5.3-Flash），而计费与调度按小写
 * 匹配，因此填充映射时统一转小写，避免客户端写法不同导致匹配不上。
 */
function normalizeModelName(name: string): string {
  return name.trim().toLowerCase()
}

/** 按 id 删除映射行。用 id 而非索引，避免连续删除时索引前移导致漏删。 */
function removeMappingRow(id: number) {
  mappingRows.value = mappingRows.value.filter((row) => row.id !== id)
}

/**
 * 去前缀映射：把 `vendor/model` 形式的模型名映射成 `model`（全小写）。
 *
 * 很多聚合平台的上游模型名带厂商前缀（z-ai/glm-5.3-flash、meta/llama-3.3），
 * 而客户端习惯直接写 `glm-5.3-flash`。这里按最后一个 `/` 切分生成映射：
 * 客户端名 = 去前缀后的部分，上游名 = 完整名（均转小写）。
 *
 * 整体替换而非追加：与「从模型清单填充」互斥。两种规则混在一起会产生
 * 同一客户端名指向不同上游名的冲突行（如 glm-5.3-flash 既是自身又是 z-ai 的别名）。
 * 无前缀的模型保留恒等映射，保证清单里的模型都能被调用。
 */
function fillMappingStripped() {
  const seen = new Set<string>()
  const rows: MappingRow[] = []
  for (const raw of parsedModels.value) {
    const model = normalizeModelName(raw)
    if (!model) continue
    const slash = model.lastIndexOf('/')
    const hasPrefix = slash > 0 && slash < model.length - 1
    const clientName = hasPrefix ? model.slice(slash + 1).trim() : model
    if (!clientName || seen.has(clientName)) continue
    seen.add(clientName)
    rows.push({ id: nextRowID(), from: clientName, to: model })
  }
  mappingRows.value = rows
}

/** 新增一个空映射行。 */
function addMappingRow() {
  mappingRows.value.push({ id: nextRowID(), from: '', to: '' })
}

/**
 * 恒等映射：模型名 → 自身（全小写）。
 *
 * 与「去前缀映射」互斥：先清空再生成，避免两种规则混在一起产生
 * 同一客户端名指向不同上游名的冲突行。
 */
function fillMappingFromModels() {
  const seen = new Set<string>()
  const rows: MappingRow[] = []
  for (const raw of parsedModels.value) {
    const model = normalizeModelName(raw)
    if (!model || seen.has(model)) continue
    seen.add(model)
    rows.push({ id: nextRowID(), from: model, to: model })
  }
  mappingRows.value = rows
}

const fetchingModels = ref(false)
const fetchModelsError = ref('')
const fetchTempKey = ref('')
const fetchModelsNotice = ref('')

/** 从平台上游拉取模型清单，写入文本框（用户确认后再保存）。 */
async function handleFetchModels() {
  fetchModelsError.value = ''
  fetchModelsNotice.value = ''
  if (!form.value.base_url.trim()) {
    fetchModelsError.value = t('admin.platforms.models.fetchNeedBaseUrl')
    return
  }
  // 平台还没保存时后端拿不到账号的 key；多数上游的 /v1/models 是公开的，
  // 所以临时 key 设为可选——只有上游要求鉴权时才需要填。
  // 这个 key 只用于这一次拉取请求，不会被保存到任何地方。
  const tempKey = fetchTempKey.value.trim()
  fetchingModels.value = true
  try {
    const result = await adminAPI.platforms.fetchModels(form.value.id || 'unsaved', {
      base_url: form.value.base_url.trim(),
      api_key: tempKey || undefined
    })
    if (!result.models?.length) {
      fetchModelsError.value = t('admin.platforms.models.fetchEmpty')
      return
    }
    modelList.value = result.models.map((m) => m.trim().toLowerCase())
    syncModelsText()
    fetchModelsNotice.value = t('admin.platforms.models.fetchSuccess', { count: result.models.length })
  } catch (error: any) {
    // 后端已把上游的 401/403/404 翻译成可操作的说明，这里直接展示。
    fetchModelsError.value =
      error?.response?.data?.message || error?.message || t('admin.platforms.models.fetchFailed')
  } finally {
    fetchingModels.value = false
  }
}

async function load() {
  loading.value = true
  try {
    platforms.value = await adminAPI.platforms.list()
  } catch (error: any) {
    appStore.showError(error?.message || t('admin.platforms.loadFailed'))
  } finally {
    loading.value = false
  }
}

async function loadProxies() {
  try {
    proxies.value = await adminAPI.proxies.getAll()
  } catch {
    proxies.value = []
  }
}

function openCreate() {
  editing.value = false
  form.value = emptyForm()
  void loadProxies()
  modelList.value = []
  modelSearch.value = ''
  selectedModels.value = []
  newModelInput.value = ''
  syncModelsText()
  mappingRows.value = []
  pricingEntries.value = []
  fetchTempKey.value = ''
  formError.value = ''
  dialogVisible.value = true
}

function openEdit(platform: CustomPlatform) {
  editing.value = true
  form.value = {
    ...platform,
    default_proxy_mode: platform.default_proxy_mode || 'rotate',
    default_proxy_id: platform.default_proxy_id ?? null
  }
  void loadProxies()
  modelList.value = [...(platform.models ?? [])]
  modelSearch.value = ''
  selectedModels.value = []
  newModelInput.value = ''
  syncModelsText()
  mappingRows.value = Object.entries(platform.model_mapping ?? {})
    .map(([from, to]) => ({ id: nextRowID(), from, to }))
  pricingEntries.value = pricingFromAPI(platform.model_pricing)
  formError.value = ''
  dialogVisible.value = true
}

function closeDialog() {
  dialogVisible.value = false
  formError.value = ''
}

async function handleSubmit() {
  formError.value = ''
  // 映射存在格式错误时阻止提交：否则用户以为存进去了，实际被丢弃。
  if (mappingIssues.value.length > 0) {
    formError.value = t('admin.platforms.mapping.blocked')
    scrollToFormError()
    return
  }
  // 自动丢弃空白定价条目：用户点过「添加定价」又没填任何内容时，不应被
  // "requires at least one model" 挡住保存——那条目本来就代表"不配"。
  const effectivePricing = pricingEntries.value.filter((entry) =>
    entry.models.some((m) => m.trim() !== '')
  )
  if (effectivePricing.length !== pricingEntries.value.length) {
    pricingEntries.value = effectivePricing
  }
  const payload: CustomPlatform = {
    ...form.value,
    default_concurrency: numberOrUndefined(form.value.default_concurrency),
    default_priority: numberOrUndefined(form.value.default_priority),
    default_rate_multiplier: numberOrUndefined(form.value.default_rate_multiplier),
    default_load_factor: numberOrUndefined(form.value.default_load_factor),
    default_base_rpm: numberOrUndefined(form.value.default_base_rpm),
    default_pool_mode_retry_count: numberOrUndefined(form.value.default_pool_mode_retry_count),
    default_min_request_interval_seconds: numberOrUndefined(form.value.default_min_request_interval_seconds),
    default_quota_reset_seconds: numberOrUndefined(form.value.default_quota_reset_seconds),
    default_proxy_mode: form.value.default_proxy_mode || 'rotate',
    default_proxy_id:
      form.value.default_proxy_mode === 'specified'
        ? (numberOrUndefined(form.value.default_proxy_id) ?? null)
        : null,
    models: parsedModels.value,
    model_mapping: parsedMapping.value,
    model_pricing: pricingToAPI(effectivePricing)
  }
  // 映射为空时传空对象而非 undefined，便于后端清空已有配置。
  if (Object.keys(payload.model_mapping ?? {}).length === 0) {
    payload.model_mapping = {}
  }
  saving.value = true
  try {
    if (editing.value) {
      await adminAPI.platforms.update(payload.id, payload)
    } else {
      await adminAPI.platforms.create(payload)
    }
    appStore.showSuccess(t('admin.platforms.saveSuccess'))
    closeDialog()
    await load()
    await refreshCatalog()
  } catch (error: any) {
    const raw = error?.response?.data?.message || error?.message || ''
    formError.value = humanizeSaveError(raw) || t('admin.platforms.saveFailed')
    scrollToFormError()
  } finally {
    saving.value = false
  }
}

const formErrorRef = ref<HTMLElement | null>(null)

/** 报错提示在弹窗底部，视口外时用户看不到——出现报错就滚到它。 */
function scrollToFormError() {
  nextTick(() => {
    formErrorRef.value?.scrollIntoView({ behavior: 'smooth', block: 'center' })
  })
}

/** 把后端的英文校验信息换成用户能看懂并知道怎么处理的中文。 */
function humanizeSaveError(message: string): string {
  const m = message.trim()
  if (!m) return ''
  if (m.includes('model_pricing entry requires at least one model')) {
    return t('admin.platforms.errors.pricingNeedsModel')
  }
  if (m.includes('is reserved by a built-in platform')) {
    return t('admin.platforms.errors.idReserved')
  }
  if (m.includes('is priced more than once')) {
    return t('admin.platforms.errors.pricingDuplicateModel')
  }
  if (m.includes('wildcards') && m.includes('overlap')) {
    return t('admin.platforms.errors.pricingWildcardOverlap')
  }
  if (m.includes('default test model') && m.includes('not in the model list')) {
    return t('admin.platforms.errors.testModelNotInList')
  }
  if (m.includes('must match')) {
    return t('admin.platforms.errors.idFormat')
  }
  return m
}

async function handleDelete(platform: CustomPlatform) {
  const confirmed = window.confirm(
    t('admin.platforms.deleteConfirm', { name: platform.display_name, count: platform.account_count ?? 0 })
  )
  if (!confirmed) return
  try {
    await adminAPI.platforms.remove(platform.id)
    appStore.showSuccess(t('admin.platforms.deleteSuccess'))
    await load()
    await refreshCatalog()
  } catch (error: any) {
    appStore.showError(
      error?.response?.data?.message || error?.message || t('admin.platforms.deleteFailed')
    )
  }
}

/**
 * 平台配置变更后重新拉取并注入平台清单，让账号创建页、分组页等立即看到新平台，
 * 无需刷新页面。
 */
const addKeysVisible = ref(false)
const addKeysPlatform = ref<CustomPlatform | null>(null)
/** 该平台默认分组的 ID：只用于「去创建 API 密钥」跳转预选。 */
const addKeysDefaultGroupId = ref<number | null>(null)

/**
 * 添加 Key 之后的下一步：带着本平台默认分组去「API 密钥」页，建 Key 弹窗会自动
 * 打开并预选该分组，不用新手自己去想该选哪个。
 */
function goCreateKey(groupId: number | null) {
  addKeysVisible.value = false
  router.push({
    path: '/keys',
    query: { create: '1', ...(groupId != null ? { group: String(groupId) } : {}) }
  })
}

async function openAddKeys(platform: CustomPlatform) {
  addKeysPlatform.value = platform
  addKeysDefaultGroupId.value = null
  addKeysVisible.value = true
  try {
    // 分组成员已按平台派生；这里只找本平台的默认分组 ID，供「去创建 API 密钥」预选。
    const list = await adminAPI.groups.getByPlatform(platform.id)
    addKeysDefaultGroupId.value = list.find((g) => g.name === `${platform.id}-default`)?.id ?? null
  } catch {
    addKeysDefaultGroupId.value = null
  }
}

const testingPlatformId = ref('')
const testDialogVisible = ref(false)
const testSummary = ref<import('@/api/admin/platforms').ModelTestSummary | null>(null)
/** 结果弹窗对应的平台（测试结束后还要用它来移除不可用模型）。 */
const testedPlatformId = ref('')
const removingUnavailable = ref(false)

/** 单个模型的探测时限（秒），与后端 platformModelTestRequestTimeout 一致，只用于文案。 */
const MODEL_TEST_TIMEOUT_SECONDS = 45

/** 逐个测试平台下的模型是否可用。 */
async function handleTestModels(platform: CustomPlatform) {
  testingPlatformId.value = platform.id
  testedPlatformId.value = platform.id
  testSummary.value = null
  try {
    const summary = await adminAPI.platforms.testModels(platform.id)
    testSummary.value = summary
    testDialogVisible.value = true
    if (summary.failed === 0) {
      appStore.showSuccess(t('admin.platforms.test.allPassed', { count: summary.passed }))
    } else {
      appStore.showWarning(
        t('admin.platforms.test.someFailed', {
          passed: summary.passed,
          unavailable: testUnavailable.value.length,
          timedOut: testTimedOut.value.length,
          unstable: testUnstable.value.length
        })
      )
    }
  } catch (error: any) {
    appStore.showError(
      error?.response?.data?.message || error?.message || t('admin.platforms.test.failed')
    )
  } finally {
    testingPlatformId.value = ''
  }
}

type ModelTestResult = import('@/api/admin/platforms').ModelTestResult

// 分类规则（哪些算不可用、哪些可以移除）在 platformModelState.ts 里，单独有测试钉住。
const testState = modelTestState

/** 真正不可用的：只有上游明确拒绝这一类模型时才算，限流/报错/超时都不算。 */
// —— 后台「测试上游全部模型」 ——

const testJobId = ref('')
const testJob = ref<import('@/api/admin/platforms').ModelTestJob | null>(null)
const testJobPlatform = ref<CustomPlatform | null>(null)
const applyingAvailable = ref(false)
let testJobTimer: ReturnType<typeof setTimeout> | null = null

/** 后台任务的结果统一走同一个弹窗：转成旧的 summary 形状，复用分类/展示逻辑。 */
const jobResults = computed(() => testJob.value?.Results ?? [])

async function handleTestAllModels(platform: CustomPlatform) {
  testingPlatformId.value = platform.id
  testJobPlatform.value = platform
  testJob.value = null
  testJobId.value = ''
  try {
    const started = await adminAPI.platforms.startTestAllModels(platform.id, { refresh: true })
    testJobId.value = started.job_id
    testDialogVisible.value = true
    pollTestJob()
  } catch (error: any) {
    appStore.showError(
      error?.response?.data?.message || error?.message || t('admin.platforms.test.failed')
    )
    testingPlatformId.value = ''
  }
}

/** 每秒轮询一次；任务结束（done/failed）就停。 */
function pollTestJob() {
  if (testJobTimer) clearTimeout(testJobTimer)
  testJobTimer = setTimeout(async () => {
    if (!testJobId.value) return
    try {
      const job = await adminAPI.platforms.getTestJob(testJobId.value)
      testJob.value = job
      if (job.Status === 'running') {
        pollTestJob()
        return
      }
      testingPlatformId.value = ''
      if (job.Status === 'failed') {
        appStore.showError(job.Error || t('admin.platforms.test.jobFailed'))
      } else if (job.Failed === 0 && job.TimedOut === 0) {
        appStore.showSuccess(t('admin.platforms.test.allPassed', { count: job.Passed }))
      } else {
        appStore.showWarning(
          t('admin.platforms.test.someFailed', {
            passed: job.Passed,
            unavailable: job.Failed,
            timedOut: job.TimedOut,
            unstable: 0
          })
        )
      }
    } catch {
      // 单次轮询失败不终止：任务在后端继续，下一次轮询会拿到。
      pollTestJob()
    }
  }, 1000)
}

/**
 * 把「测试通过」的模型写进平台清单。
 * 上游名进清单；客户端名用去前缀后的短名（vendor/model → model），
 * 这样用户调用时不必记住前缀，映射也一并生成。
 */
async function applyAvailableModels() {
  const platform = testJobPlatform.value
  if (!platform) return
  const passed = (testJob.value?.Results ?? []).filter((r) => r.ok).map((r) => r.model)
  if (passed.length === 0) return
  const mapping: Record<string, string> = {}
  for (const upstream of passed) {
    const short = stripVendorPrefix(upstream)
    mapping[short] = upstream
  }
  applyingAvailable.value = true
  try {
    await adminAPI.platforms.update(platform.id, {
      ...platform,
      models: passed,
      model_mapping: mapping,
      default_test_model: stripVendorPrefix(passed[0])
    })
    appStore.showSuccess(t('admin.platforms.test.usedAvailable', { count: passed.length }))
    await load()
    await refreshCatalog()
  } catch (error: any) {
    appStore.showError(
      error?.response?.data?.message || error?.message || t('admin.platforms.saveFailed')
    )
  } finally {
    applyingAvailable.value = false
  }
}

/** vendor/model → model；没有斜杠原样返回。 */
function stripVendorPrefix(model: string): string {
  const idx = model.lastIndexOf('/')
  return idx >= 0 ? model.slice(idx + 1) : model
}

const testUnavailable = computed(() => (testSummary.value?.results ?? []).filter((r) => testState(r) === 'fail'))
const testTimedOut = computed(() => (testSummary.value?.results ?? []).filter((r) => testState(r) === 'timeout'))
const testUnstable = computed(() => (testSummary.value?.results ?? []).filter((r) => testState(r) === 'error'))

const sortedTestResults = computed(() => sortModelTestResults(testSummary.value?.results ?? []))

const TEST_STATE_LABEL: Record<ModelTestState, string> = {
  ok: 'admin.platforms.test.ok',
  fail: 'admin.platforms.test.fail',
  timeout: 'admin.platforms.test.timeout',
  error: 'admin.platforms.test.unstable'
}

const TEST_STATE_BADGE: Record<ModelTestState, string> = {
  ok: 'bg-green-100 text-green-700 dark:bg-green-900/40 dark:text-green-300',
  fail: 'bg-red-100 text-red-700 dark:bg-red-900/40 dark:text-red-300',
  timeout: 'bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-300',
  error: 'bg-orange-100 text-orange-700 dark:bg-orange-900/40 dark:text-orange-300'
}

/** 失败原因换成一句人话：上游甩回来的多是 JSON 片段，原文放在鼠标悬停的 title 里备查。 */
function testDetail(item: ModelTestResult): string {
  if (item.timed_out) {
    if ((item.error ?? '').includes('not started')) return t('admin.platforms.test.notStartedDetail')
    return t('admin.platforms.test.timeoutDetail', { seconds: MODEL_TEST_TIMEOUT_SECONDS })
  }
  const raw = item.error ?? ''
  const status = item.status_code ?? 0
  const key = 'admin.platforms.test.reason.'
  if (status === 404 || /not found for account|404 page not found/i.test(raw)) return t(key + 'notFound')
  if (status === 401 || status === 403) return t(key + 'auth', { status })
  if (status === 429) return t(key + 'rateLimited')
  if (status === 422) return t(key + 'rejected', { status })
  if (status === 400) return t(key + 'badRequest', { status })
  if (status >= 500) return t(key + 'upstreamError', { status })
  return raw ? raw.slice(0, 160) : '—'
}

/** 把「不可用」的模型从平台清单里拿掉：上游明确说没有、或它不是对话模型的，留着只会让
 * 用户调用时报错。超时、限流、上游报错的都不动——那些不是模型的问题，移除了就是误删。
 *
 * 顺带把默认测试模型换成刚验证可用的第一个：自动选的那个（清单里排最前的）
 * 很可能正是被移除的，留着它，账号页的「测试连接」就会一直失败。
 */
async function removeUnavailableModels() {
  const platform = platforms.value.find((p) => p.id === testedPlatformId.value)
  if (!platform || !testSummary.value) return
  const bad = new Set(testUnavailable.value.map((r) => r.model))
  if (bad.size === 0) return

  const models = (platform.models ?? []).filter((m) => !bad.has(m))
  const model_mapping = Object.fromEntries(
    Object.entries(platform.model_mapping ?? {}).filter(([, to]) => !bad.has(to))
  )
  // 测的是上游名；对外（清单、默认测试模型）要用映射左侧的客户端名。
  const clientName = (upstream: string) =>
    Object.entries(platform.model_mapping ?? {}).find(([, to]) => to === upstream)?.[0] ?? upstream
  const firstOk = testSummary.value.results.find((r) => r.ok)
  const default_test_model = firstOk ? clientName(firstOk.model) : ''

  removingUnavailable.value = true
  try {
    await adminAPI.platforms.update(platform.id, { ...platform, models, model_mapping, default_test_model })
    const removed = (platform.models?.length ?? 0) - models.length
      + Object.keys(platform.model_mapping ?? {}).length - Object.keys(model_mapping).length
    appStore.showSuccess(t('admin.platforms.test.removed', { count: removed }))
    testDialogVisible.value = false
    await load()
    await refreshCatalog()
  } catch (error: any) {
    appStore.showError(
      error?.response?.data?.message || error?.message || t('admin.platforms.test.removeFailed')
    )
  } finally {
    removingUnavailable.value = false
  }
}

async function refreshCatalog() {
  try {
    const catalog = await adminAPI.platforms.getCatalog()
    setPlatformCatalog(catalog)
  } catch {
    // 清单刷新失败不影响已保存的配置，下次进页面会重试。
  }
}

onMounted(load)

// 关窗或离开页面时停掉轮询：任务在后端继续，重开结果弹窗会重新拉。
onUnmounted(() => {
  if (testJobTimer) clearTimeout(testJobTimer)
})
</script>
